<script>
  // Negotiation: pick (or create) the Windshift workspace the crew works on,
  // browse its initiatives and epics, and discuss any of them with the Product
  // Owner, Architect and Lead Designer. Every message is a comment on the
  // Windshift item; approving asks the PO to create the agreed child items.
  import Plus from '@lucide/svelte/icons/plus';
  import AlertBox from '../lib/components/AlertBox.svelte';
  import Avatar from '../lib/components/Avatar.svelte';
  import Badge from '../lib/components/Badge.svelte';
  import Button from '../lib/components/Button.svelte';
  import EmptyState from '../lib/components/EmptyState.svelte';
  import Input from '../lib/components/Input.svelte';
  import NativeSelect from '../lib/components/NativeSelect.svelte';
  import Spinner from '../lib/components/Spinner.svelte';
  import Textarea from '../lib/components/Textarea.svelte';
  import FormModal from '../lib/dialogs/FormModal.svelte';
  import { renderMarkdown } from '../lib/utils/render-markdown.js';
  import BacklogTree from './BacklogTree.svelte';
  import { crewApi, flattenBacklog, itemUrl, mentionedRoles, speakerVariant, typesBelow } from './api.js';
  import WorkspacePicker from './WorkspacePicker.svelte';

  let { negotiators = [], windshiftUrl = '', selected = $bindable('') } = $props();

  const POLL_MS = 3000;
  const WORKSPACE_KEY = 'crew.negotiate.workspace';

  let rooms = $state([]);
  let choices = $state([]);
  let workspaceId = $state(localStorage.getItem(WORKSPACE_KEY) ?? '');
  let backlog = $state(null);
  let backlogLoading = $state(false);
  let backlogError = $state('');
  let thread = $state(null);
  let error = $state('');
  let threadError = $state('');
  let sending = $state(false);
  let discussing = $state('');
  let attachKey = $state('');
  let draft = $state('');
  let askOnly = $state([]);

  // New item (initiative, epic, feature…) form.
  let showNew = $state(false);
  let creating = $state(false);
  let newError = $state('');
  let newParent = $state('');
  let newType = $state('');
  let newTitle = $state('');
  let newBrief = $state('');

  const roleName = $derived(Object.fromEntries(negotiators.map((n) => [n.key, n.name])));
  const busy = $derived((thread?.pending?.length ?? 0) > 0);
  const isOpen = $derived(thread?.room?.status === 'open');
  const mentioned = $derived(mentionedRoles(draft, negotiators));
  const responders = $derived(askOnly.length ? askOnly : mentioned.length ? mentioned : negotiators.map((n) => n.key));
  const current = $derived(choices.find((c) => String(c.id) === String(workspaceId)));
  const types = $derived(backlog?.types ?? []);
  const topTypes = $derived(typesBelow(types, null));
  const flat = $derived(flattenBacklog(backlog?.items));
  const treeRooms = $derived(new Set(flat.map(({ item }) => item.room).filter(Boolean)));
  const otherRooms = $derived(
    rooms.filter((r) => String(r.workspace_id) === String(workspaceId) && !treeRooms.has(r.key)),
  );
  const parentItem = $derived(flat.find(({ item }) => String(item.id) === newParent)?.item);
  const newTypes = $derived(parentItem ? typesBelow(types, parentItem.level) : topTypes);
  const newTypeName = $derived(newTypes.find((t) => String(t.id) === newType)?.name ?? 'feature');

  async function loadRooms() {
    try {
      rooms = await crewApi.rooms();
    } catch (e) {
      error = e.message;
    }
  }

  async function loadChoices() {
    try {
      choices = await crewApi.choices();
      if (!choices.some((c) => String(c.id) === String(workspaceId)) && choices.length) {
        selectWorkspace(String(choices[0].id));
      }
    } catch (e) {
      error = e.message;
    }
  }

  async function loadBacklog(id = workspaceId) {
    if (!id) return;
    backlogLoading = true;
    try {
      const b = await crewApi.backlog(Number(id));
      if (String(id) === String(workspaceId)) {
        backlog = b;
        backlogError = '';
      }
    } catch (e) {
      if (String(id) === String(workspaceId)) backlogError = e.message;
    } finally {
      backlogLoading = false;
    }
  }

  async function refresh() {
    error = '';
    await Promise.all([loadChoices(), loadRooms(), loadBacklog()]);
  }

  function selectWorkspace(id) {
    workspaceId = id;
    localStorage.setItem(WORKSPACE_KEY, id);
  }

  async function loadThread(key = selected) {
    if (!key) return;
    try {
      const t = await crewApi.thread(key);
      if (key === selected) {
        thread = t;
        threadError = '';
        // A room opened from another tab switches the picker to its workspace.
        if (t.room.workspace_id && String(t.room.workspace_id) !== String(workspaceId)) {
          selectWorkspace(String(t.room.workspace_id));
        }
      }
    } catch (e) {
      if (key === selected) threadError = e.message;
    }
  }

  $effect(() => {
    loadRooms();
    loadChoices();
  });

  $effect(() => {
    const id = workspaceId;
    backlog = null;
    backlogError = '';
    if (id) loadBacklog(id);
  });

  $effect(() => {
    const key = selected;
    thread = null;
    threadError = '';
    askOnly = [];
    if (key) loadThread(key);
  });

  // Poll while agents are answering so replies appear as they are posted.
  $effect(() => {
    if (!busy) return;
    const key = selected;
    const timer = setInterval(async () => {
      await loadThread(key);
      if (!thread?.pending?.length) {
        loadRooms();
        loadBacklog();
      }
    }, POLL_MS);
    return () => clearInterval(timer);
  });

  function openNew(parent = null) {
    newParent = parent ? String(parent.id) : '';
    const below = parent ? typesBelow(types, parent.level) : topTypes;
    newType = below.length ? String(below[0].id) : '';
    newTitle = '';
    newBrief = '';
    newError = '';
    showNew = true;
  }

  async function createRoom() {
    creating = true;
    newError = '';
    try {
      const room = await crewApi.createRoom(Number(workspaceId), newTitle.trim(), newBrief.trim(), {
        itemTypeId: Number(newType),
        parentId: Number(newParent),
      });
      showNew = false;
      await Promise.all([loadRooms(), loadBacklog()]);
      selected = room.key;
    } catch (e) {
      newError = e.message;
    } finally {
      creating = false;
    }
  }

  async function discuss(item) {
    if (item.room) {
      selected = item.room;
      return;
    }
    discussing = item.key;
    error = '';
    try {
      const room = await crewApi.attachRoom(item.key);
      await Promise.all([loadRooms(), loadBacklog()]);
      selected = room.key;
    } catch (e) {
      error = e.message;
    } finally {
      discussing = '';
    }
  }

  async function attach(event) {
    event.preventDefault();
    error = '';
    try {
      const room = await crewApi.attachRoom(attachKey.trim());
      attachKey = '';
      await Promise.all([loadRooms(), loadBacklog()]);
      selected = room.key;
    } catch (e) {
      error = e.message;
    }
  }

  async function send() {
    const text = draft.trim();
    if (!text || sending || busy) return;
    sending = true;
    threadError = '';
    try {
      await crewApi.post(selected, text, askOnly);
      draft = '';
      askOnly = [];
      await loadThread();
      await loadRooms();
    } catch (e) {
      threadError = e.message;
    } finally {
      sending = false;
    }
  }

  async function approve() {
    const msg =
      'Approve this item? The Product Owner will create the agreed child items under it in Windshift and record the decision.';
    if (!confirm(msg)) return;
    threadError = '';
    try {
      await crewApi.approve(selected);
      await loadThread();
    } catch (e) {
      threadError = e.message;
    }
  }

  function toggleAsk(key) {
    askOnly = askOnly.includes(key) ? askOnly.filter((k) => k !== key) : [...askOnly, key];
  }

  function onComposerKey(event) {
    if (event.key === 'Enter' && (event.ctrlKey || event.metaKey)) {
      event.preventDefault();
      send();
    }
  }

  function formatTime(value) {
    const d = new Date(value);
    return Number.isNaN(d.getTime()) ? '' : d.toLocaleString();
  }
</script>

<p class="text-sm text-[var(--ds-text-subtle)]">
  Shape the next initiative, epic or feature with {negotiators.map((n) => n.name).join(', ')}. Pick a workspace, then
  discuss an item from its backlog or start a new one. Every message is a comment on the Windshift item, and nothing
  reaches the backlog until you approve.
</p>

<div class="mt-4 rounded border border-[var(--ds-border)] p-3">
  <WorkspacePicker {choices} bind:value={workspaceId} onChange={selectWorkspace} onRefresh={refresh} />
</div>

{#if error}
  <div class="mt-4"><AlertBox type="error" message={error} /></div>
{/if}

<div class="mt-4 grid gap-4 lg:grid-cols-[24rem_1fr]">
  <aside class="flex flex-col gap-3" aria-label="Backlog and rooms">
    <div class="flex items-center justify-between gap-2">
      <h2 class="text-sm font-semibold">
        {topTypes.length ? types.map((t) => `${t.name}s`).join(' & ') : 'Backlog'}
      </h2>
      <Button
        variant="primary"
        size="small"
        icon={Plus}
        onclick={() => openNew()}
        disabled={!workspaceId}
        dataTestid="crew-new-room"
      >
        New {topTypes.length === 1 ? topTypes[0].name.toLowerCase() : 'item'}
      </Button>
    </div>

    {#if !workspaceId}
      <p class="text-sm text-[var(--ds-text-subtle)]">Pick or create a workspace.</p>
    {:else if backlogError}
      <AlertBox type="error" message={backlogError} />
    {:else if !backlog && backlogLoading}
      <p class="flex items-center gap-2 text-sm text-[var(--ds-text-subtle)]"><Spinner size="sm" /> Loading backlog…</p>
    {:else if backlog && !backlog.items.length}
      <p class="text-sm text-[var(--ds-text-subtle)]">
        {types.length
          ? `No ${types.map((t) => t.name.toLowerCase() + 's').join(' or ')} yet. Start one to negotiate it with the crew.`
          : 'This workspace has no portfolio item types (such as Initiative or Epic). New rooms become features.'}
      </p>
    {:else if backlog}
      <BacklogTree
        items={backlog.items}
        {types}
        selectedRoom={selected}
        busyKey={discussing}
        onDiscuss={discuss}
        onAddChild={openNew}
      />
      {#if backlog.truncated}
        <p class="text-xs text-[var(--ds-text-subtle)]">Showing the first 200 items.</p>
      {/if}
    {/if}

    {#if otherRooms.length}
      <h2 class="mt-2 text-sm font-semibold">Other rooms</h2>
      <ul class="flex flex-col gap-1" data-testid="crew-room-list">
        {#each otherRooms as r (r.key)}
          <li>
            <button
              type="button"
              class="w-full rounded border px-3 py-2 text-left text-sm transition-colors hover:bg-[var(--ds-background-neutral-hovered)]
                {selected === r.key ? 'border-[var(--ds-border-focused)] bg-[var(--ds-background-neutral-hovered)]' : 'border-[var(--ds-border)]'}"
              onclick={() => (selected = r.key)}
              aria-current={selected === r.key ? 'true' : undefined}
            >
              <div class="flex items-center justify-between gap-2">
                <span class="font-mono text-xs text-[var(--ds-text-subtle)]">{r.key}</span>
                {#if r.busy}
                  <Spinner size="sm" />
                {:else if r.status === 'approved'}
                  <Badge size="xs" variant="success">approved</Badge>
                {:else if r.error}
                  <Badge size="xs" variant="danger">error</Badge>
                {/if}
              </div>
              <div class="truncate">{r.title}</div>
            </button>
          </li>
        {/each}
      </ul>
    {/if}

    <form class="flex gap-2" onsubmit={attach}>
      <Input
        size="small"
        bind:value={attachKey}
        placeholder="Any item key, e.g. {current?.key ?? 'KEY'}-12"
        ariaLabel="Item key to open as a room"
      />
      <Button type="submit" size="small" variant="default" disabled={!attachKey.trim()}>Discuss</Button>
    </form>
  </aside>
  <section aria-label="Negotiation thread">
    {#if !selected}
      <EmptyState
        title="Pick or start a negotiation"
        description="Describe a feature idea; the panel replies with value, feasibility and UX viewpoints as comments on a Windshift feature."
      />
    {:else if !thread && !threadError}
      <p class="text-sm text-[var(--ds-text-subtle)]" aria-live="polite">Loading discussion…</p>
    {:else}
      {#if thread}
        {@const link = itemUrl(windshiftUrl, thread.room.workspace_id, thread.item.id)}
        <header class="flex flex-wrap items-start justify-between gap-3 border-b border-[var(--ds-border)] pb-3">
          <div class="min-w-0">
            <h2 class="text-base font-semibold">{thread.item.title || thread.room.title}</h2>
            <div class="mt-1 flex flex-wrap items-center gap-2 text-xs text-[var(--ds-text-subtle)]">
              {#if link}
                <a class="font-mono underline" href={link} target="_blank" rel="noopener noreferrer">{thread.room.key}</a>
              {:else}
                <span class="font-mono">{thread.room.key}</span>
              {/if}
              {#if thread.item.status}<Badge size="xs">{thread.item.status}</Badge>{/if}
              <Badge size="xs" variant={isOpen ? 'info' : 'success'}>{thread.room.status}</Badge>
            </div>
          </div>
          {#if isOpen}
            <Button variant="primary" size="small" onclick={approve} disabled={busy || sending} dataTestid="crew-approve">
              Approve & create items
            </Button>
          {/if}
        </header>

        {#if thread.item.description}
          <details class="mt-3 text-sm">
            <summary class="cursor-pointer text-[var(--ds-text-subtle)]">Brief</summary>
            <div class="crew-md mt-2">{@html renderMarkdown(thread.item.description)}</div>
          </details>
        {/if}

        {#if thread.room.stories?.length}
          <div class="mt-3"><AlertBox type="success" message="Items created: {thread.room.stories.join(', ')}" /></div>
        {/if}

        <ol class="mt-4 flex flex-col gap-4" data-testid="crew-thread" aria-live="polite">
          {#each thread.messages as m (m.id)}
            <li class="flex gap-3">
              <Avatar name={m.speaker} size="sm" variant={speakerVariant(m)} />
              <div class="min-w-0 flex-1">
                <div class="flex flex-wrap items-center gap-2 text-xs">
                  <span class="text-sm font-semibold">{m.speaker}</span>
                  {#if m.role}
                    <Badge size="xs">{m.kind}{m.topic ? ` · ${m.topic}` : ''}</Badge>
                    {#if m.author && m.author !== m.speaker}
                      <span class="text-[var(--ds-text-subtle)]">via {m.author}</span>
                    {/if}
                  {/if}
                  <span class="text-[var(--ds-text-subtle)]">{formatTime(m.created_at)}</span>
                </div>
                <div class="crew-md mt-1 text-sm">{@html renderMarkdown(m.text)}</div>
              </div>
            </li>
          {:else}
            <li class="text-sm text-[var(--ds-text-subtle)]">No messages yet.</li>
          {/each}
          {#each thread.pending as key (key)}
            <li class="flex items-center gap-3 text-sm text-[var(--ds-text-subtle)]">
              <Spinner size="sm" />
              {thread.phase === 'approve' ? `${roleName[key] ?? key} is creating the items…` : `${roleName[key] ?? key} is responding…`}
            </li>
          {/each}
        </ol>

        {#if thread.error && !busy}
          <div class="mt-3"><AlertBox type="error" message="The last turn failed: {thread.error}" /></div>
        {/if}
      {/if}

      {#if threadError}
        <div class="mt-3"><AlertBox type="error" message={threadError} /></div>
      {/if}

      {#if isOpen}
        <div class="mt-4 rounded border border-[var(--ds-border)] p-3">
          <Textarea
            rows={3}
            bind:value={draft}
            onkeydown={onComposerKey}
            disabled={busy}
            placeholder={busy ? 'Waiting for the panel to finish…' : 'Message the panel (Ctrl+Enter to send). Use @architect to ask someone directly.'}
            data-testid="crew-composer"
          />
          <div class="mt-2 flex flex-wrap items-center justify-between gap-2">
            <div class="flex flex-wrap items-center gap-1 text-xs">
              <span class="text-[var(--ds-text-subtle)]">Ask:</span>
              {#each negotiators as n (n.key)}
                <Button
                  size="small"
                  variant={askOnly.includes(n.key) ? 'selected' : 'default'}
                  pressed={askOnly.includes(n.key)}
                  onclick={() => toggleAsk(n.key)}
                  title="Only ask the {n.name}"
                >
                  @{n.key}
                </Button>
              {/each}
              <span class="text-[var(--ds-text-subtle)]">→ {responders.map((k) => roleName[k] ?? k).join(', ')}</span>
            </div>
            <Button variant="primary" size="small" onclick={send} loading={sending} disabled={busy || !draft.trim()}>
              Send
            </Button>
          </div>
        </div>
      {/if}
    {/if}
  </section>
</div>

<FormModal
  isOpen={showNew}
  title={parentItem ? `New ${newTypeName} under ${parentItem.key}` : `New ${newTypeName}`}
  subtitle="Creates the item in Windshift and opens a negotiation room on it."
  saveLabel="Start negotiation"
  saving={creating}
  saveDisabled={!newTitle.trim()}
  onSave={createRoom}
  onCancel={() => (showNew = false)}
>
  <div class="flex flex-col gap-3" data-testid="crew-new-room-form">
    {#if newTypes.length > 1}
      <div>
        <label class="mb-1 block text-sm font-medium" for="crew-new-type">Type</label>
        <NativeSelect
          id="crew-new-type"
          bind:value={newType}
          options={newTypes.map((t) => ({ value: String(t.id), label: t.name }))}
        />
      </div>
    {/if}
    {#if parentItem}
      <p class="text-sm text-[var(--ds-text-subtle)]">
        Parent: <span class="font-mono">{parentItem.key}</span>
        {parentItem.title}
      </p>
    {/if}
    <div>
      <label class="mb-1 block text-sm font-medium" for="crew-room-title">Title</label>
      <Input id="crew-room-title" bind:value={newTitle} required maxlength={200} />
    </div>
    <div>
      <label class="mb-1 block text-sm font-medium" for="crew-room-brief">Brief</label>
      <Textarea
        id="crew-room-brief"
        rows={6}
        bind:value={newBrief}
        placeholder="Problem, who it is for, what success looks like…"
      />
    </div>
    {#if newError}
      <p class="text-sm text-[var(--ds-text-danger)]">{newError}</p>
    {/if}
  </div>
</FormModal>

<style>
  .crew-md :global(p) {
    margin: 0.25rem 0;
  }
  .crew-md :global(ul) {
    list-style: disc;
    padding-left: 1.25rem;
  }
  .crew-md :global(ol) {
    list-style: decimal;
    padding-left: 1.25rem;
  }
  .crew-md :global(h1),
  .crew-md :global(h2),
  .crew-md :global(h3) {
    font-weight: 600;
    margin: 0.5rem 0 0.25rem;
  }
  .crew-md :global(code) {
    font-family: var(--ds-font-mono, monospace);
    font-size: 0.85em;
  }
  .crew-md :global(a) {
    text-decoration: underline;
  }
</style>

