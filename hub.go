package main

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

type hub struct {
	db  *sql.DB
	key string
	mu  sync.Mutex
	now func() time.Time
}

func randomKey() string {
	var b [32]byte
	rand.Read(b[:])
	return base64.RawURLEncoding.EncodeToString(b[:])
}

func openHub(dir string) (*hub, error) {
	path, err := prepareHubStorage(dir)
	if err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	h := &hub{db: db, now: time.Now}
	if err = h.init(); err != nil {
		db.Close()
		return nil, err
	}
	return h, nil
}
func (h *hub) init() error {
	if _, err := h.db.Exec(`CREATE TABLE IF NOT EXISTS household (id INTEGER PRIMARY KEY CHECK(id=1), parent TEXT NOT NULL, state BLOB NOT NULL)`); err != nil {
		return err
	}
	if _, err := h.db.Exec(`INSERT OR IGNORE INTO household VALUES(1,?,?)`, randomKey(), []byte(`{"profiles":[],"devices":[]}`)); err != nil {
		return err
	}
	if err := h.db.QueryRow(`SELECT parent FROM household WHERE id=1`).Scan(&h.key); err != nil {
		return err
	}
	if len(h.key) != 43 {
		return errors.New("invalid parent key")
	}
	if err := h.initParentAccess(); err != nil {
		return err
	}
	return h.initUIDApprovals()
}
func reply(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
func fail(w http.ResponseWriter, code int, msg string) {
	reply(w, code, map[string]string{"error": msg})
}
func (h *hub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'; object-src 'none'")
	// Setup and session administration are CLI-only. Docker's loopback-published
	// port does not make the forwarded peer loopback inside the container.
	switch r.URL.Path {
	case "/api/claim", "/api/login", "/api/logout", "/api/bindings-approve", "/api/bindings-revoke":
		fail(w, 403, "Use the local Hub CLI")
		return
	}
	if servePage(w, r) {
		return
	}
	if r.URL.Path == "/api/uid-approvals" {
		h.serveUIDApprovals(w, r)
		return
	}
	key, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	deviceRoute := r.URL.Path == "/api/policy" || r.URL.Path == "/api/ack"
	parentRoute := !deviceRoute && r.URL.Path != "/api/enroll"
	if parentRoute && (!ok || !h.parentAuthorized(r.Context(), h.db, key)) {
		fail(w, 401, "Invalid parent key")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 65536))
	if err != nil {
		fail(w, 400, "Invalid body")
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	var db interface {
		parentReader
		Exec(string, ...any) (sql.Result, error)
	} = h.db
	var tx *sql.Tx
	if parentRoute || r.Method == "POST" {
		// The early check only rejects invalid requests before reading the body.
		// Recheck every parent route in the SAME SQLite snapshot as its state
		// and time-zone reads. A CLI transition committed before this snapshot
		// must be observed. For writes, a later transition either waits for our
		// commit or makes our write fail (SQLITE_BUSY / SQLITE_BUSY_SNAPSHOT).
		// Never retry a write using an authorization decision from an old snapshot.
		// Enrollment and ACK also rewrite household state: fence those reads and
		// writes against independent parent/approval transactions as well.
		tx, err = h.db.BeginTx(r.Context(), nil)
		if err != nil {
			fail(w, 500, "Storage unavailable")
			return
		}
		defer tx.Rollback()
		db = tx
		if parentRoute && !h.parentAuthorized(r.Context(), tx, key) {
			fail(w, 401, "Invalid parent key")
			return
		}
	}
	var raw []byte
	var s state
	if err := db.QueryRowContext(r.Context(), `SELECT state FROM household WHERE id=1`).Scan(&raw); err != nil || json.Unmarshal(raw, &s) != nil {
		fail(w, 500, "Storage unavailable")
		return
	}
	if r.Method == "GET" && r.URL.Path == "/api/state" {
		var zone string
		if err := tx.QueryRowContext(r.Context(), `SELECT time_zone FROM parent_access WHERE id=1`).Scan(&zone); err != nil {
			fail(w, 500, "Storage unavailable")
			return
		}
		// Do not emit household data if the transaction failed or was canceled.
		if err := tx.Commit(); err != nil {
			fail(w, 500, "Storage unavailable")
			return
		}
		reply(w, 200, struct {
			public
			TimeZone string `json:"timeZone"`
		}{s.public, zone})
		return
	}
	var client *device
	if deviceRoute {
		if ok && len(key) == 43 {
			for id, c := range s.Credentials {
				if c.Token == digest(key) {
					client = s.device(id)
					break
				}
			}
		}
		if client == nil {
			fail(w, 401, "Invalid device token")
			return
		}
		if r.Method == "GET" && r.URL.Path == "/api/policy" {
			profiles := []profile{}
			for _, p := range s.Profiles {
				if slices.Contains(client.ProfileIDs, p.ID) {
					profiles = append(profiles, p)
				}
			}
			reply(w, 200, map[string]any{"schemaVersion": 1, "deviceId": client.ID, "revision": client.Revision, "profiles": profiles})
			return
		}
	}
	if r.Method != "POST" {
		fail(w, 404, "Unknown route")
		return
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	decode := func(v any) bool { return dec.Decode(v) == nil && dec.Decode(new(any)) == io.EOF }
	var result any
	var invalidate []string
	switch r.URL.Path {
	case "/api/invite", "/api/revoke":
		var in struct {
			ID string `json:"id"`
		}
		if !decode(&in) {
			fail(w, 400, "Invalid request")
			return
		}
		d := s.device(in.ID)
		if d == nil {
			fail(w, 404, "Unknown device")
			return
		}
		if r.URL.Path == "/api/revoke" {
			invalidate = append(invalidate, d.ID)
			delete(s.Credentials, d.ID)
			d.Applied = 0
			d.Paired = false
			d.LastAck = 0
			result = d
			break
		}
		if d.Paired {
			fail(w, 409, "Revoke the existing device first")
			return
		}
		if s.Credentials == nil {
			s.Credentials = make(map[string]credential)
		}
		invite := randomKey()
		exp := h.now().Add(10 * time.Minute).Unix()
		s.Credentials[d.ID] = credential{Invite: digest(invite), Expires: exp}
		result = map[string]any{"invite": invite, "expires": exp}
	case "/api/enroll":
		var in struct {
			Invite string `json:"invite"`
		}
		if !decode(&in) || len(in.Invite) != 43 {
			fail(w, 401, "Invalid invitation")
			return
		}
		for id, c := range s.Credentials {
			if c.Invite == digest(in.Invite) && h.now().Unix() < c.Expires {
				d := s.device(id)
				if d == nil {
					break
				}
				token := randomKey()
				s.Credentials[id] = credential{Token: digest(token)}
				d.Paired = true
				result = map[string]string{"deviceId": id, "token": token}
				break
			}
		}
		if result == nil {
			fail(w, 401, "Invalid invitation")
			return
		}
	case "/api/ack":
		var in struct {
			Revision int `json:"revision"`
		}
		if !decode(&in) || in.Revision != client.Revision {
			fail(w, 409, "Fetch current policy")
			return
		}
		client.Applied = in.Revision
		client.LastAck = h.now().Unix()
		result = map[string]bool{"ok": true}
	case "/api/profiles":
		var in struct {
			profile
			Paused *bool `json:"paused"`
		}
		if !decode(&in) || !in.valid() {
			fail(w, 400, "Check the name, layout, daily limit, app IDs and website hostnames")
			return
		}
		p := in.profile
		if in.Paused != nil {
			p.Paused = *in.Paused
		}
		if p.ID == "" {
			p.ID = randomKey()
			p.Revision = 1
			s.Profiles = append(s.Profiles, p)
		} else {
			i := s.index(p.ID)
			if i < 0 || s.Profiles[i].Revision != p.Revision {
				fail(w, 409, "Profile changed. Refresh first.")
				return
			}
			if in.Paused == nil {
				p.Paused = s.Profiles[i].Paused
			}
			p.Revision++
			s.Profiles[i] = p
			for j, d := range s.Devices {
				if slices.Contains(d.ProfileIDs, p.ID) {
					s.Devices[j].Revision++
					invalidate = append(invalidate, d.ID)
				}
			}
		}
		result = p
	case "/api/devices":
		var in struct {
			ID         string   `json:"id"`
			Revision   int      `json:"revision"`
			Name       string   `json:"name"`
			ProfileIDs []string `json:"profileIds"`
		}
		if !decode(&in) || !nameOK(in.Name) || len(in.ProfileIDs) == 0 {
			fail(w, 400, "Enter a name and choose at least one profile")
			return
		}
		for i, id := range in.ProfileIDs {
			if s.index(id) < 0 || slices.Contains(in.ProfileIDs[:i], id) {
				fail(w, 400, "Invalid assignment")
				return
			}
		}
		var d *device
		if in.ID == "" {
			s.Devices = append(s.Devices, device{ID: randomKey()})
			d = &s.Devices[len(s.Devices)-1]
		} else {
			d = s.device(in.ID)
			if d == nil || d.Revision != in.Revision {
				fail(w, 409, "Device changed. Refresh first.")
				return
			}
		}
		d.Name = in.Name
		d.ProfileIDs = in.ProfileIDs
		d.Revision++
		invalidate = append(invalidate, d.ID)
		result = d
	default:
		fail(w, 404, "Unknown route")
		return
	}
	next, err := json.Marshal(s)
	if err != nil {
		fail(w, 500, "Cannot encode changes")
		return
	}
	if _, err = db.Exec(`UPDATE household SET state=? WHERE id=1`, next); err != nil {
		fail(w, 500, "Changes not saved")
		return
	}
	for _, id := range invalidate {
		if err := invalidateApprovals(tx, id); err != nil {
			fail(w, 500, "Changes not saved")
			return
		}
	}
	if tx != nil {
		if err := tx.Commit(); err != nil {
			fail(w, 500, "Changes not saved")
			return
		}
	}
	reply(w, 200, result)
}

type profile struct {
	ID           string   `json:"id"`
	Revision     int      `json:"revision"`
	Name         string   `json:"name"`
	DailyMinutes int      `json:"dailyMinutes"`
	Layout       string   `json:"layout"`
	Paused       bool     `json:"paused"`
	Apps         []string `json:"allowedApps"`
	Hosts        []string `json:"allowedHosts"`
}
type device struct {
	Paired     bool     `json:"paired"`
	Applied    int      `json:"applied"`
	LastAck    int64    `json:"lastAck"`
	ID         string   `json:"id"`
	Revision   int      `json:"revision"`
	Name       string   `json:"name"`
	ProfileIDs []string `json:"profileIds"`
}
type public struct {
	Profiles []profile `json:"profiles"`
	Devices  []device  `json:"devices"`
}
type state struct {
	public
	Credentials map[string]credential `json:"credentials"`
}
type credential struct {
	Invite, Token string
	Expires       int64
}

func digest(v string) string {
	sum := sha256.Sum256([]byte(v))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}
func (s *state) index(id string) int {
	return slices.IndexFunc(s.Profiles, func(p profile) bool { return p.ID == id })
}
func (s *state) device(id string) *device {
	for i, d := range s.Devices {
		if d.ID == id {
			return &s.Devices[i]
		}
	}
	return nil
}

var appID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._+-]{0,99}$`)
var hostname = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

func nameOK(v string) bool { return strings.TrimSpace(v) != "" && len(v) <= 120 }
func (p profile) valid() bool {
	if !nameOK(p.Name) || p.DailyMinutes < 1 || p.DailyMinutes > 1440 || (p.Layout != "guided" && p.Layout != "standard") || len(p.Apps) > 100 || len(p.Hosts) > 100 || p.Apps == nil || p.Hosts == nil {
		return false
	}
	for _, app := range p.Apps {
		if !appID.MatchString(app) {
			return false
		}
	}
	for _, host := range p.Hosts {
		if len(host) > 253 || !strings.Contains(host, ".") {
			return false
		}
		for _, part := range strings.Split(host, ".") {
			if !hostname.MatchString(part) {
				return false
			}
		}
	}
	return true
}
