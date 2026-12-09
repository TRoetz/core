<script>
  // Agent terminals: one harness session per crew member, started in a
  // workspace's checkout or the member's own folder.
  import IconPlus from '@tabler/icons-svelte-runes/icons/plus';
  import IconRefresh from '@tabler/icons-svelte-runes/icons/refresh';
  import IconTerminal2 from '@tabler/icons-svelte-runes/icons/terminal-2';
  import AlertBox from '../lib/components/AlertBox.svelte';
  import Badge from '../lib/components/Badge.svelte';
  import Button from '../lib/components/Button.svelte';
  import EmptyState from '../lib/components/EmptyState.svelte';
  import Input from '../lib/components/Input.svelte';
  import NativeSelect from '../lib/components/NativeSelect.svelte';
  import FormModal from '../lib/dialogs/FormModal.svelte';
  import AgentTerminal from './AgentTerminal.svelte';
  import { crewApi } from './api.js';

  let { selected = $bindable(''), startRole = $bindable('') } = $props();

  let terminals = $state([]);
  let members = $state([]);
  let workspaces = $state([]);
  let error = $state('');
  let showStart = $state(false);
  let starting = $state(false);
  let startError = $state('');
  let form = $state({ role: '', workspace: '', dir: '' });

  const current = $derived(terminals.find((t) => t.id === selected));
  const member = $derived(members.find((m) => m.role === form.role));

  async function refresh() {
    try {
      const [t, h] = await Promise.all([crewApi.terminals(), crewApi.harness()]);
      terminals = t;
      members = h.members;
      if (selected && !t.some((x) => x.id === selected)) selected = '';
      error = '';
    } catch (e) {
      error = e.message;
    }
  }

  $effect(() => {
    refresh();
    crewApi
      .projects()
      .then((p) => (workspaces = p.map((x) => x.workspace)))
      .catch(() => {});
    const timer = setInterval(refresh, 5000);
    return () => clearInterval(timer);
  });

  // Another tab can ask to open a terminal for a role.
  $effect(() => {
    if (startRole) {
      openStart(startRole);
      startRole = '';
    }
  });

  function openStart(role = '') {
    form = { role: role || members.find((m) => !m.problem)?.role || '', workspace: '', dir: '' };
    startError = '';
    showStart = true;
  }

  async function start() {
    starting = true;
    startError = '';
    try {
      const info = await crewApi.startTerminal(form);
      showStart = false;
      await refresh();
      selected = info.id;
    } catch (e) {
      startError = e.message;
    } finally {
      starting = false;
    }
  }

  function stopped(id) {
    terminals = terminals.filter((t) => t.id !== id);
    if (selected === id) selected = '';
    refresh();
  }

  const statusVariant = (s) => ({ working: 'info', idle: 'success', ready: 'success', exited: 'neutral' })[s] ?? 'warning';
</script>

{#if error}
  <div class="mb-4"><AlertBox type="error" message={error} /></div>
{/if}

<div class="grid gap-4 lg:grid-cols-[18rem_1fr]">
  <aside class="flex flex-col gap-3" aria-label="Terminals">
    <div class="flex items-center justify-between gap-2">
      <h2 class="text-sm font-semibold">Running</h2>
      <div class="flex gap-1">
        <button type="button" class="rounded p-1 hover:bg-[var(--ds-background-neutral-hovered)]" aria-label="Refresh" onclick={refresh}>
          <IconRefresh class="h-4 w-4" />
        </button>
        <Button variant="primary" size="small" icon={IconPlus} onclick={() => openStart()} dataTestid="crew-new-terminal">New terminal</Button>
      </div>
    </div>
    <ul class="flex flex-col gap-1" data-testid="crew-terminal-list">
      {#each terminals as t (t.id)}
        <li>
          <button
            type="button"
            class="w-full rounded border px-3 py-2 text-left text-sm transition-colors hover:bg-[var(--ds-background-neutral-hovered)]
              {selected === t.id ? 'border-[var(--ds-border-focused)] bg-[var(--ds-background-neutral-hovered)]' : 'border-[var(--ds-border)]'}"
            onclick={() => (selected = t.id)}
            aria-current={selected === t.id ? 'true' : undefined}
          >
            <div class="flex items-center justify-between gap-2">
              <span class="truncate font-medium">{t.name}</span>
              <Badge size="xs" variant={statusVariant(t.status)}>{t.status}</Badge>
            </div>
            <div class="mt-1 flex items-center gap-1 text-xs text-[var(--ds-text-subtle)]">
              {#if t.workspace}<span>{t.workspace} ·</span>{/if}
              <span class="truncate font-mono">{t.work_dir}</span>
            </div>
            {#if t.pending?.length}
              <Badge size="xs" variant="warning">{t.pending.length} waiting for you</Badge>
            {/if}
          </button>
        </li>
      {:else}
        <li class="text-sm text-[var(--ds-text-subtle)]">No terminals yet.</li>
      {/each}
    </ul>

    <h2 class="mt-2 text-sm font-semibold">Crew</h2>
    <ul class="flex flex-col gap-1 text-sm">
      {#each members as m (m.role)}
        <li class="flex items-center justify-between gap-2">
          <span class="truncate" title={m.problem || `${m.harness.adapter} · ${m.harness.approval_mode}`}>
            {m.name}
            {#if m.problem}<Badge size="xs" variant="danger">!</Badge>{/if}
          </span>
          <button
            type="button"
            class="rounded p-1 hover:bg-[var(--ds-background-neutral-hovered)] disabled:opacity-40"
            aria-label="Open a terminal for {m.name}"
            title={m.problem || 'Open a terminal'}
            disabled={Boolean(m.problem)}
            onclick={() => openStart(m.role)}
          >
            <IconTerminal2 class="h-4 w-4" />
          </button>
        </li>
      {/each}
    </ul>
  </aside>

  <div>
    {#if current}
      {#key current.id}
        <AgentTerminal info={current} onStopped={stopped} />
      {/key}
    {:else}
      <EmptyState
        title="No terminal selected"
        description="Open a terminal to run a crew member's agent (OMP over RPC) with its skills, model and approvals. Answer its questions and approvals here."
      />
    {/if}
  </div>
</div>

<FormModal
  isOpen={showStart}
  title="New terminal"
  subtitle="Starts the member's harness with its configuration, skills and governed approvals."
  saveLabel="Start"
  saving={starting}
  saveDisabled={!form.role}
  onSave={start}
  onCancel={() => (showStart = false)}
>
  <div class="flex flex-col gap-3" data-testid="crew-new-terminal-form">
    <div>
      <label class="mb-1 block text-sm font-medium" for="crew-term-role">Crew member</label>
      <NativeSelect
        id="crew-term-role"
        bind:value={form.role}
        options={members.map((m) => ({ value: m.role, label: m.problem ? `${m.name} (unavailable)` : m.name }))}
      />
    </div>
    {#if member}
      <div class="flex flex-wrap gap-1 text-xs">
        <Badge size="xs">{member.harness.adapter} · {member.harness.mode}</Badge>
        <Badge size="xs">approvals: {member.harness.approval_mode}</Badge>
        {#if member.harness.model}<Badge size="xs">{member.harness.model}</Badge>{/if}
        <Badge size="xs">{member.skills.length} skills</Badge>
      </div>
      {#if member.problem}<AlertBox type="warning" message={member.problem} />{/if}
    {/if}
    <div>
      <label class="mb-1 block text-sm font-medium" for="crew-term-ws">Workspace</label>
      <NativeSelect
        id="crew-term-ws"
        bind:value={form.workspace}
        options={[{ value: '', label: 'None' }, ...workspaces.map((w) => ({ value: w.key, label: `${w.key} — ${w.name}` }))]}
      />
    </div>
    <div>
      <label class="mb-1 block text-sm font-medium" for="crew-term-dir">Working directory</label>
      <Input id="crew-term-dir" bind:value={form.dir} placeholder="Default: the workspace's project path, or the member's own folder" />
      <p class="mt-1 text-xs text-[var(--ds-text-subtle)]">Must be inside a project path or a governance work root.</p>
    </div>
    {#if startError}<AlertBox type="error" message={startError} />{/if}
  </div>
</FormModal>
