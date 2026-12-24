"use strict";
const $ = id => document.getElementById(id);
let key = "", state, editing, kind;
const node = (tag, text, cls) => {
  const el = document.createElement(tag);
  if (text !== undefined) el.textContent = text;
  if (cls) el.className = cls;
  return el;
};
async function api(path, body) {
  const response = await fetch('/api/' + path, {
    method: body ? 'POST' : 'GET',
    headers: {Authorization: 'Bearer ' + key, 'Content-Type': 'application/json'},
    body: body ? JSON.stringify(body) : undefined, cache: 'no-store', credentials: 'omit'
  });
  const data = await response.json();
  if (!response.ok) throw new Error(data.error || 'Request failed');
  return data;
}
function button(label, action) {
  const b = node('button', label);
  b.onclick = async () => {
    b.disabled = true;
    try { await action(); } catch (e) { $('status').textContent = e.message; }
    finally { b.disabled = false; }
  };
  return b;
}
async function load() {
  state = await api('state');
  $('access').hidden = true;
  $('home').hidden = $('logout').hidden = false;
  $('status').textContent = '';
  const {profiles, devices} = state;
  $('nProfiles').textContent = profiles.length;
  $('nDevices').textContent = devices.length;
  $('addDevice').disabled = !profiles.length;
  $('profiles').replaceChildren(); $('devices').replaceChildren();
  if (!profiles.length) $('profiles').append(node('div', 'Start with a child profile. Choose a daily allowance, apps and websites.', 'empty'));
  if (!devices.length) $('devices').append(node('div', 'No computers yet. Each computer can have one child or several siblings.', 'empty'));
  for (const profile of profiles) {
    const card = node('article'), row = node('div', undefined, 'row'), actions = node('div', undefined, 'actions');
    row.append(node('h3', profile.name), node('span', profile.paused ? 'Paused' : profile.layout, 'badge'));
    actions.append(button('Edit', () => edit('profiles', profile)), button(profile.paused ? 'Resume' : 'Pause', async () => {
      await api('profiles', {...profile, paused: !profile.paused}); await load();
    }));
    card.append(row, node('strong', profile.dailyMinutes + ' min / day'),
      node('p', 'Apps: ' + (profile.allowedApps.join(', ') || 'None')),
      node('p', 'Sites: ' + (profile.allowedHosts.join(', ') || 'None')), actions);
    $('profiles').append(card);
  }
  for (const d of devices) {
    const card = node('article'), actions = node('div', undefined, 'actions');
    const names = profiles.filter(p => d.profileIds.includes(p.id)).map(p => p.name);
    const sync = !d.paired ? 'Not enrolled' : d.applied === d.revision ? 'Acknowledged' : 'Pending';
    actions.append(button('Edit', () => edit('devices', d)));
    if (!d.paired) actions.append(button('Create invitation', async () => {
      const result = await api('invite', {id:d.id});
      $('secret').value = result.invite; $('invite').showModal(); $('secret').select();
    }));
    else actions.append(button('Revoke access', async () => {
      if (confirm('Revoke access for ' + d.name + '? Offline rules cannot be recalled.')) {
        await api('revoke', {id:d.id}); await load();
      }
    }));
    card.append(node('h3', d.name), node('p', names.join(' · ')), node('p', sync + ' · Revision ' + d.revision));
    if (sync === 'Pending') card.append(node('p', 'Last acknowledged revision: ' + (d.applied || 'none yet')));
    if (d.lastAck) card.append(node('p', 'Last acknowledgement: ' + new Date(d.lastAck * 1000).toLocaleString()));
    card.append(actions); $('devices').append(card);
  }
}
function edit(type, record) {
  kind = type; editing = record;
  const child = kind === 'profiles';
  $('title').textContent = (record ? 'Edit ' : 'Add ') + (child ? 'child' : 'computer');
  $('error').textContent = ''; $('name').value = record?.name || '';
  $('rules').disabled = $('rules').hidden = !child;
  $('assign').disabled = $('assign').hidden = child;
  $('minutes').value = record?.dailyMinutes ?? 60;
  $('layout').value = record?.layout ?? 'guided';
  $('apps').value = record?.allowedApps?.join(', ') || '';
  $('hosts').value = record?.allowedHosts?.join(', ') || '';
  $('choices').replaceChildren();
  for (const p of state.profiles) {
    const label = node('label'), check = node('input');
    check.type = 'checkbox'; check.value = p.id; check.checked = record?.profileIds?.includes(p.id) || false;
    label.append(check,p.name); $('choices').append(label);
  }
  $('edit').showModal(); $('name').focus();
}
const list = id => [...new Set($(id).value.split(/[,\n]+/).map(s => s.trim()).filter(Boolean))];
$('editor').onsubmit = async e => {
  e.preventDefault(); $('save').disabled = true;
  const body = {id:editing?.id, revision:editing?.revision, name:$('name').value.trim()};
  if (kind === 'profiles') Object.assign(body, {dailyMinutes:Number($('minutes').value),layout:$('layout').value,
    paused:editing?.paused ?? false, allowedApps:list('apps'), allowedHosts:list('hosts').map(h=>h.toLowerCase())});
  else body.profileIds = [...$('choices').querySelectorAll(':checked')].map(c=>c.value);
  try { await api(kind, body); $('edit').close(); await load(); }
  catch (err) { ($('edit').open ? $('error') : $('status')).textContent = err.message; }
  finally { $('save').disabled = false; }
};
$('login').onsubmit = async e => {
  e.preventDefault(); key = $('key').value.trim(); $('key').value = '';
  try { await load(); } catch (err) { key = ''; $('loginError').textContent = err.message; }
};
$('copy').onclick = async () => {
  try { await navigator.clipboard.writeText(document.querySelector('code').textContent); $('copy').textContent='Copied'; }
  catch { $('loginError').textContent='Select the command and copy it manually.'; }
};
$('addProfile').onclick = () => edit('profiles');
$('addDevice').onclick = () => edit('devices');
$('refresh').onclick = () => load().catch(e => $('status').textContent = e.message);
$('logout').onclick = () => location.reload();
$('close').onclick = () => $('edit').close();
$('done').onclick = () => $('invite').close();
$('invite').onclose = () => $('secret').value = '';
