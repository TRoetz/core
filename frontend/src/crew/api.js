// Thin client for the crew console API (crew serve). The console never talks
// to Windshift directly; the crew backend does that over MCP/REST.

async function request(path, options = {}) {
  const res = await fetch(path, {
    ...options,
    headers: { Accept: 'application/json', ...options.headers },
  });
  let body = null;
  try {
    body = await res.json();
  } catch {
    // Non-JSON error bodies fall back to the status code.
  }
  if (!res.ok) {
    throw new Error(body?.error || `${path}: HTTP ${res.status}`);
  }
  return body;
}

const getJSON = (path) => request(path);

// POSTs are JSON-only: the console rejects other content types (CSRF guard).
const postJSON = (path, data = {}) =>
  request(path, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(data),
  });

const sendJSON = (method, path, data) =>
  request(path, {
    method,
    headers: { 'Content-Type': 'application/json' },
    body: data === undefined ? undefined : JSON.stringify(data),
  });

const project = (id) => `api/projects/${encodeURIComponent(id)}`;
const terminal = (id) => `api/terminals/${encodeURIComponent(id)}`;
const room = (key) => `api/negotiate/rooms/${encodeURIComponent(key)}`;
const planningSession = (id) => `api/planning/sessions/${encodeURIComponent(id)}`;

export const crewApi = {
  version: () => getJSON('api/version'),
  roles: () => getJSON('api/roles'),
  ai: () => getJSON('api/ai'),
  negotiators: () => getJSON('api/negotiate/negotiators'),
  workspaces: () => getJSON('api/negotiate/workspaces'),
  rooms: () => getJSON('api/negotiate/rooms'),
  createRoom: (workspaceId, title, brief, { itemTypeId = 0, parentId = 0 } = {}) =>
    postJSON('api/negotiate/rooms', {
      workspace_id: workspaceId,
      title,
      brief,
      item_type_id: itemTypeId || undefined,
      parent_id: parentId || undefined,
    }),
  attachRoom: (key) => postJSON('api/negotiate/rooms/attach', { key }),
  thread: (key) => getJSON(room(key)),
  post: (key, text, to = []) => postJSON(`${room(key)}/messages`, { text, to }),
  approve: (key) => postJSON(`${room(key)}/approve`),
  projects: () => getJSON('api/projects'),
  project: (workspaceId) => getJSON(project(workspaceId)),
  choices: () => getJSON('api/projects/workspaces'),
  createWorkspace: ({ name, key, description = '' }) =>
    postJSON('api/projects/workspaces', { name, key, description }),
  assign: (workspaceId) => postJSON(`${project(workspaceId)}/assign`),
  unassign: (workspaceId) => postJSON(`${project(workspaceId)}/unassign`),
  backlog: (workspaceId) => getJSON(`${project(workspaceId)}/backlog`),
  skills: () => getJSON('api/skills'),
  harness: () => getJSON('api/harness'),
  configureMember: (role, override) =>
    sendJSON('PUT', `api/roles/${encodeURIComponent(role)}/harness`, override),
  resetMember: (role) => sendJSON('DELETE', `api/roles/${encodeURIComponent(role)}/harness`),
  terminals: () => getJSON('api/terminals'),
  startTerminal: ({ role, workspace = '', dir = '' }) =>
    postJSON('api/terminals', { role, workspace: workspace || undefined, dir: dir || undefined }),
  stopTerminal: (id) => sendJSON('DELETE', terminal(id)),
  terminalInput: (id, kind, text = '') => postJSON(`${terminal(id)}/input`, { kind, text }),
  answer: (id, answer) => postJSON(`${terminal(id)}/answer`, answer),
  terminalEventsUrl: (id) => `${terminal(id)}/events`,
  // AgenticWorkPlatform integration; routes return service errors while awp.enabled is off.
  awpStatus: () => getJSON('api/awp/status'),
  awpProjects: () => getJSON('api/awp/projects'),
  awpAgents: () => getJSON('api/awp/agents'),
  awpSync: () => postJSON('api/awp/sync'),
  awpSyncAgents: () => postJSON('api/awp/sync-agents'),
  awpAutopilot: () => getJSON('api/awp/autopilot'),
  awpSetAutopilot: (enabled) => sendJSON('PUT', 'api/awp/autopilot', { enabled }),
  // Solution planning: the console proxies /api/planning/* to AWP (no
  // cross-origin call from the browser); see PLANNING-CONTRACT.md.
  planningSessions: () => getJSON('api/planning/sessions'),
  planningSession: (id) => getJSON(planningSession(id)),
  createPlanningSession: ({ title, detail, problemStatement }) =>
    postJSON('api/planning/sessions', { title, detail, problemStatement }),
  planningTurn: (id, op, extra = {}) => postJSON(`${planningSession(id)}/turn`, { op, ...extra }),
  planningFinalize: (id) => postJSON(`${planningSession(id)}/finalize`),
  planningArtifacts: (id) => getJSON(`${planningSession(id)}/artifacts`),
  planningAttachmentUrl: (id, name) => `${planningSession(id)}/attachments/${encodeURIComponent(name)}`,
  planningArtifactUrl: (id, name) => `${planningSession(id)}/artifacts/${encodeURIComponent(name)}`,
  uploadPlanningAttachment: (id, file, caption = '') => {
    const form = new FormData();
    form.append('file', file);
    if (caption) form.append('caption', caption);
    return request(`${planningSession(id)}/attachments`, { method: 'POST', body: form });
  },
};

/** Link to a Windshift item. */
export function itemUrl(windshiftUrl, workspaceId, itemId) {
  if (!windshiftUrl || !workspaceId || !itemId) return '';
  return `${windshiftUrl.replace(/\/+$/, '')}/workspaces/${workspaceId}/items/${itemId}`;
}

/** Avatar variant for a message speaker: each negotiator gets its own colour. */
export function speakerVariant(message) {
  const byRole = { product_owner: 'blue', architect: 'purple', lead_designer: 'teal' };
  if (!message.role) return 'neutral';
  return byRole[message.role] ?? 'orange';
}

/** Roles the human addressed with @key or @bot-user (lower-case). */
export function mentionedRoles(text, negotiators) {
  const found = new Set();
  for (const [, name] of (text ?? '').toLowerCase().matchAll(/@([a-z][a-z0-9_-]*)/g)) {
    const role = (negotiators ?? []).find((n) => n.key === name || n.bot_user === name);
    if (role) found.add(role.key);
  }
  return [...found];
}

/** Badge variant for a Windshift agent run status. */
export function runVariant(status) {
  if (['succeeded', 'completed', 'done'].includes(status)) return 'success';
  if (['failed', 'error', 'cancelled', 'canceled', 'timed_out'].includes(status)) return 'danger';
  if (['running', 'leased', 'in_progress'].includes(status)) return 'info';
  return 'neutral';
}

/**
 * Status of a role's or connection's AI binding from GET /api/ai.
 * Returns { level: 'ok' | 'warning' | 'error', text }.
 */
export function aiStatus(binding) {
  if (!binding) return { level: 'error', text: 'Not configured' };
  if (binding.error) return { level: 'error', text: binding.error };
  if (binding.provider_type !== 'local' && !binding.api_key_env) {
    return { level: 'warning', text: 'No api_key_env' };
  }
  if (binding.provider_type !== 'local' && !binding.api_key_set) {
    return { level: 'warning', text: `${binding.api_key_env} is not set` };
  }
  return { level: 'ok', text: 'Ready' };
}

/** Splits roles into the negotiation panel and the delivery team. */
export function partitionRoles(roles) {
  const negotiators = [];
  const delivery = [];
  for (const role of roles ?? []) {
    (role.negotiator ? negotiators : delivery).push(role);
  }
  return { negotiators, delivery };
}

/** Human-readable summary of a role trigger. */
export function describeTrigger(trigger) {
  const parts = [trigger.event];
  if (trigger.to_status) parts.push(`→ ${trigger.to_status}`);
  if (trigger.item_types?.length) parts.push(`[${trigger.item_types.join(', ')}]`);
  if (trigger.labels?.length) parts.push(`#${trigger.labels.join(' #')}`);
  return parts.join(' ');
}

/** Item types one hierarchy level below `level`, or the top portfolio level when `level` is null. */
export function typesBelow(types, level) {
  const list = types ?? [];
  if (!list.length) return [];
  const target = level == null ? Math.min(...list.map((t) => t.level)) : level + 1;
  return list.filter((t) => t.level === target);
}

/** Depth-first list of backlog items with their depth, for indented pickers. */
export function flattenBacklog(items, depth = 0) {
  return (items ?? []).flatMap((item) => [
    { item, depth },
    ...flattenBacklog(item.children, depth + 1),
  ]);
}

/** Windshift workspace keys: an upper-case letter then 1-9 letters or digits. */
export function validWorkspaceKey(key) {
  return /^[A-Z][A-Z0-9]{1,9}$/.test(key ?? '');
}

/** Suggests a workspace key from a name: word initials, or the first letters of a single word. */
export function suggestWorkspaceKey(name) {
  const words = (name ?? '').toUpperCase().match(/[A-Z0-9]+/g) ?? [];
  const firstLetter = words.findIndex((w) => /^[A-Z]/.test(w));
  if (firstLetter < 0) return '';
  const rest = words.slice(firstLetter);
  const key = rest.length > 1 ? rest.map((w) => w[0]).join('') : rest[0];
  return key.slice(0, 10).padEnd(2, 'X');
}

// ---- Agent terminals ----------------------------------------------------

const ansi = {
  reset: '\x1b[0m',
  dim: '\x1b[2m',
  bold: '\x1b[1m',
  red: '\x1b[31m',
  green: '\x1b[32m',
  yellow: '\x1b[33m',
  cyan: '\x1b[36m',
};

/** xterm needs CRLF line endings. */
const crlf = (s) => (s ?? '').replace(/\r?\n/g, '\r\n');

/**
 * Renders a harness event as ANSI text for xterm.js. Text deltas are written
 * as-is; everything else gets its own line. Returns '' for events that are
 * not shown (e.g. thinking when hidden).
 */
export function renderTerminalEvent(e, { showThinking = false } = {}) {
  const line = (color, text) => `\r\n${color}${crlf(text)}${ansi.reset}\r\n`;
  switch (e.type) {
    case 'text':
      return crlf(e.text);
    case 'thinking':
      return showThinking ? `${ansi.dim}${crlf(e.text)}${ansi.reset}` : '';
    case 'input':
      return line(ansi.bold + ansi.cyan, `you › ${e.text ?? ''}`);
    case 'tool_start':
      return line(ansi.dim, `▸ ${e.tool}${e.text ? ` ${e.text}` : ''}`);
    case 'tool_end':
      return e.is_error
        ? line(ansi.red, `✗ ${e.tool}: ${(e.text ?? '').split('\n')[0].slice(0, 200)}`)
        : '';
    case 'status':
      return ['ready', 'idle'].includes(e.text) ? line(ansi.dim, `[${e.text}]`) : '';
    case 'notice': {
      const color =
        e.status === 'error' ? ansi.red : e.status === 'warning' ? ansi.yellow : ansi.dim;
      return line(color, `! ${e.text}`);
    }
    case 'request':
      return line(
        ansi.yellow,
        `? ${e.request?.title || 'The agent asks a question'} (answer below)`
      );
    case 'result':
      return e.text ? line(ansi.green, `— ${e.text}`) : '';
    case 'exit':
      return line(ansi.bold, `[session ended${e.text ? `: ${e.text}` : ''}]`);
    default:
      return '';
  }
}

/** Status of a terminal from the event stream; null keeps the current one. */
export function terminalStatus(e) {
  if (e.type === 'status') return e.text;
  if (e.type === 'exit') return 'exited';
  return null;
}

/**
 * Applies an event to the list of pending requests (questions and approvals
 * waiting for a human).
 */
export function applyPending(pending, e) {
  if (e.type === 'request' && e.request && !pending.some((r) => r.id === e.request.id)) {
    return [...pending, e.request];
  }
  if (e.type === 'request_closed' || (e.type === 'exit' && pending.length)) {
    return e.type === 'exit' ? [] : pending.filter((r) => r.id !== e.request_id);
  }
  return pending;
}

/** Initial form values for a request; checkboxes start unchecked. */
export function requestDefaults(req) {
  return Object.fromEntries(
    (req.fields ?? []).map((f) => [f.name, f.type === 'checkbox' ? '' : (f.value ?? '')])
  );
}

/** Builds the answer payload for a request. */
export function buildAnswer(req, { value = '', confirmed, data = {}, cancelled = false } = {}) {
  if (cancelled) return { request_id: req.id, cancelled: true };
  switch (req.kind) {
    case 'confirm':
      return { request_id: req.id, confirmed: Boolean(confirmed) };
    case 'form':
      return { request_id: req.id, data };
    default:
      return { request_id: req.id, value };
  }
}

/** Composer input kinds, labelled for the agent's current state. */
export function composerKinds(status) {
  const working = status === 'working';
  return [
    { kind: 'prompt', label: working ? 'Queue prompt' : 'Prompt', enabled: true },
    { kind: 'steer', label: 'Steer', enabled: working },
    { kind: 'follow_up', label: 'Follow-up', enabled: working },
  ];
}

// ---- Member harness configuration ----------------------------------------

const lines = (s) =>
  (s ?? '')
    .split('\n')
    .map((l) => l.trim())
    .filter(Boolean);
const approvals = ['allow', 'prompt', 'deny'];

/** Form state for a member's Console override (blank = inherit). */
export function overrideToForm(override) {
  const h = override?.harness ?? {};
  return {
    adapter: h.adapter ?? '',
    mode: h.mode ?? '',
    model: h.model ?? '',
    thinking: h.thinking ?? '',
    approval_mode: h.approval_mode ?? '',
    unattended: h.unattended ?? '',
    mcp: h.mcp ?? '',
    max_cost_usd: h.max_cost_usd ? String(h.max_cost_usd) : '',
    max_time: h.max_time ?? '',
    persist_session: h.persist_session == null ? '' : String(h.persist_session),
    tools: (h.tools ?? []).join(', '),
    tool_approvals: Object.entries(h.tool_approvals ?? {})
      .map(([tool, a]) => `${tool}=${a}`)
      .join('\n'),
    bash_rules: (h.bash_rules ?? []).map((r) => `${r.match} => ${r.approval}`).join('\n'),
    restricted_folders: (h.restricted_folders ?? []).join('\n'),
    custom_skills: override?.skills != null,
    skills: [...(override?.skills ?? [])],
  };
}

/**
 * Converts the form back to an override. Throws with a readable message when
 * a list line is malformed.
 */
export function formToOverride(form) {
  const h = {};
  for (const key of [
    'adapter',
    'mode',
    'model',
    'thinking',
    'approval_mode',
    'unattended',
    'mcp',
    'max_time',
  ]) {
    const v = (form[key] ?? '').trim();
    if (v) h[key] = v;
  }
  if (`${form.max_cost_usd ?? ''}`.trim()) {
    const cost = Number(form.max_cost_usd);
    if (!Number.isFinite(cost) || cost < 0) throw new Error('Max cost must be a positive number');
    if (cost > 0) h.max_cost_usd = cost;
  }
  if (form.persist_session === 'true' || form.persist_session === 'false') {
    h.persist_session = form.persist_session === 'true';
  }
  const tools = (form.tools ?? '')
    .split(',')
    .map((t) => t.trim())
    .filter(Boolean);
  if (tools.length) h.tools = tools;
  const ta = {};
  for (const l of lines(form.tool_approvals)) {
    const [tool, a] = l.split('=').map((s) => s.trim());
    if (!tool || !approvals.includes(a))
      throw new Error(`Tool approval "${l}" must look like tool=allow|prompt|deny`);
    ta[tool] = a;
  }
  if (Object.keys(ta).length) h.tool_approvals = ta;
  const rules = lines(form.bash_rules).map((l) => {
    const i = l.lastIndexOf('=>');
    const match = i < 0 ? '' : l.slice(0, i).trim();
    const approval = i < 0 ? '' : l.slice(i + 2).trim();
    if (!match || !approvals.includes(approval))
      throw new Error(`Bash rule "${l}" must look like pattern => allow|prompt|deny`);
    return { match, approval };
  });
  if (rules.length) h.bash_rules = rules;
  const folders = lines(form.restricted_folders);
  if (folders.length) h.restricted_folders = folders;
  const out = { harness: h };
  if (form.custom_skills) out.skills = [...form.skills];
  return out;
}
