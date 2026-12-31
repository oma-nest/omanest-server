package main

import (
	"net/http"
	"net/url"
)

// This read-only envelope makes the existing allowlist mode explicit. Its
// version is independent of schema-1 policy and profile edit revisions.
type websiteModeEnvelope struct {
	WireVersion int            `json:"wireVersion"`
	WebsiteMode string         `json:"websiteMode"`
	Policy      policySnapshot `json:"policy"`
}

type policySnapshot struct {
	SchemaVersion int       `json:"schemaVersion"`
	DeviceID      string    `json:"deviceId"`
	Revision      int       `json:"revision"`
	Profiles      []profile `json:"profiles"`
}

func replyPolicy(w http.ResponseWriter, r *http.Request, client *device, profiles []profile) {
	p := policySnapshot{SchemaVersion: 1, DeviceID: client.ID, Revision: client.Revision, Profiles: profiles}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		fail(w, 400, "Unsupported policy format")
		return
	}
	if !query.Has("format") {
		// Preserve legacy queries: supplied IDs are ignored, never authority.
		reply(w, 200, map[string]any{"schemaVersion": 1, "deviceId": client.ID, "revision": client.Revision, "profiles": profiles})
		return
	}
	// Explicit negotiation only: never accept an ambiguous version or a caller-
	// supplied device identity. Authentication has already selected the device.
	if r.URL.RawQuery != "format=website-mode-v1" {
		fail(w, 400, "Unsupported policy format")
		return
	}
	reply(w, 200, websiteModeEnvelope{WireVersion: 1, WebsiteMode: "approved-only", Policy: p})
}
