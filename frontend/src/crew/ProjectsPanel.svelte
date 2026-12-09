<script>
  // Per-project view: the Windshift workspace a crew project works in, which
  // crew agents are members and what they hold, its negotiation rooms, and
  // Windshift's own agents (Agent Studio) in that workspace.
  import AlertBox from '../lib/components/AlertBox.svelte';
  import Badge from '../lib/components/Badge.svelte';
  import Button from '../lib/components/Button.svelte';
  import Card from '../lib/components/Card.svelte';
  import EmptyState from '../lib/components/EmptyState.svelte';
  import IconArrowLeft from '@tabler/icons-svelte-runes/icons/arrow-left';
  import IconExternalLink from '@tabler/icons-svelte-runes/icons/external-link';
  import IconPlus from '@tabler/icons-svelte-runes/icons/plus';
  import IconRobot from '@tabler/icons-svelte-runes/icons/robot';
  import IconRefresh from '@tabler/icons-svelte-runes/icons/refresh';
  import IconUserMinus from '@tabler/icons-svelte-runes/icons/user-minus';
  import { crewApi, runVariant } from './api.js';

  let { selected = $bindable(null), onOpenRoom = () => {} } = $props();

  let projects = $state([]);
  let detail = $state(null);
  let error = $state('');
  let loading = $state(true);
  let loadingDetail = $state(false);
  let unassigning = $state(false);

  const members = $derived(detail?.crew?.filter((r) => r.member).length ?? 0);

  async function loadProjects() {
    loading = true;
    error = '';
    try {
      projects = await crewApi.projects();
    } catch (e) {
      error = e.message;
    } finally {
      loading = false;
    }
  }

  async function loadDetail(id) {
    loadingDetail = true;
    error = '';
    try {
      const d = await crewApi.project(id);
      if (selected === id) detail = d;
    } catch (e) {
      error = e.message;
    } finally {
      loadingDetail = false;
    }
  }

  async function unassign() {
    if (!confirm('Unassign the crew from this workspace? Its Windshift items and rooms are kept.')) return;
    unassigning = true;
    error = '';
    try {
      await crewApi.unassign(selected);
      selected = null;
      await loadProjects();
    } catch (e) {
      error = e.message;
    } finally {
      unassigning = false;
    }
  }

  $effect(() => {
    loadProjects();
  });

  $effect(() => {
    const id = selected;
    detail = null;
    if (id) loadDetail(id);
  });

  function formatTime(value) {
    if (!value) return '';
    const d = new Date(value);
    return Number.isNaN(d.getTime()) ? value : d.toLocaleString();
  }
</script>

{#if error}
  <div class="mb-4"><AlertBox type="error" message={error} /></div>
{/if}

{#if !selected}
  <p class="text-sm text-[var(--ds-text-subtle)]">
    Each crew project works in one Windshift workspace. Open a workspace to check on the crew working there and on the
    Windshift agents available in it. Map projects to workspaces with <code>projects:</code> in <code>crew.yaml</code>;
    without projects, every shared workspace the crew token can see is listed.
  </p>
  {#if loading}
    <p class="mt-4 text-sm text-[var(--ds-text-subtle)]" aria-live="polite">Loading workspaces…</p>
  {:else if projects.length === 0}
    <div class="mt-4"><EmptyState title="No workspaces" description="The crew token cannot see any shared workspace." /></div>
  {:else}
    <div class="mt-4 grid gap-4 md:grid-cols-2 lg:grid-cols-3" data-testid="crew-projects">
      {#each projects as p (p.project || p.workspace.key)}
        <Card>
          <div class="flex h-full flex-col gap-2 p-4">
            <div class="flex items-start justify-between gap-2">
              <div class="min-w-0">
                <h3 class="truncate font-semibold">{p.workspace.name || p.workspace.key}</h3>
                <p class="font-mono text-xs text-[var(--ds-text-subtle)]">{p.workspace.key}</p>
              </div>
              {#if p.configured}<Badge size="xs" variant="info">project {p.project}</Badge>{:else if p.assigned}<Badge size="xs" variant="success">crew assigned</Badge>{/if}
            </div>
            {#if p.repo}<p class="truncate text-xs text-[var(--ds-text-subtle)]" title={p.repo}>{p.repo}{p.branch ? ` · ${p.branch}` : ''}</p>{/if}
            {#if p.workspace.description}<p class="line-clamp-2 text-sm text-[var(--ds-text-subtle)]">{p.workspace.description}</p>{/if}
            {#if p.error}
              <AlertBox type="warning" message={p.error} />
            {:else}
              <div class="flex flex-wrap gap-1 text-xs">
                <Badge size="xs">{p.rooms} negotiation{p.rooms === 1 ? '' : 's'}</Badge>
              </div>
              <div class="mt-auto flex flex-wrap gap-2 pt-2">
                <Button size="small" variant="primary" onclick={() => (selected = p.workspace.id)} dataTestid="crew-open-project-{p.workspace.key}">
                  Open
                </Button>
                <Button size="small" variant="ghost" href={p.links.agents} target="_blank" icon={IconRobot}>Agents</Button>
              </div>
            {/if}
          </div>
        </Card>
      {/each}
    </div>
  {/if}
{:else}
  <div class="flex flex-wrap items-center justify-between gap-2">
    <Button size="small" variant="ghost" icon={IconArrowLeft} onclick={() => (selected = null)}>All workspaces</Button>
    <Button size="small" variant="ghost" icon={IconRefresh} onclick={() => loadDetail(selected)} loading={loadingDetail}>Refresh</Button>
  </div>

  {#if !detail}
    <p class="mt-4 text-sm text-[var(--ds-text-subtle)]" aria-live="polite">Loading workspace…</p>
  {:else}
    <header class="mt-3 flex flex-wrap items-start justify-between gap-3">
      <div>
        <h2 class="text-lg font-semibold">{detail.workspace.name} <span class="font-mono text-sm text-[var(--ds-text-subtle)]">{detail.workspace.key}</span></h2>
        <p class="text-sm text-[var(--ds-text-subtle)]">
          {#if detail.configured}Project <strong>{detail.project}</strong>{detail.repo ? ` · ${detail.repo}` : ''} · {/if}{members} of
          {detail.crew.length} crew agents are members
        </p>
      </div>
      <div class="flex flex-wrap gap-2">
        {#if detail.assigned && !detail.configured}
          <Button size="small" variant="danger-ghost" icon={IconUserMinus} loading={unassigning} onclick={unassign} dataTestid="crew-unassign">
            Unassign crew
          </Button>
        {/if}
        <Button size="small" href={detail.links.workspace} target="_blank" icon={IconExternalLink}>Open in Windshift</Button>
      </div>
    </header>

    <h3 class="mt-6 mb-2 text-base font-semibold">Crew in this workspace</h3>
    <div class="overflow-x-auto rounded border border-[var(--ds-border)]">
      <table class="w-full text-left text-sm" data-testid="crew-project-roster">
        <thead class="text-xs text-[var(--ds-text-subtle)]">
          <tr>
            <th class="px-3 py-2">Agent</th>
            <th class="px-3 py-2">Windshift user</th>
            <th class="px-3 py-2">Member</th>
            <th class="px-3 py-2">Assigned items</th>
          </tr>
        </thead>
        <tbody>
          {#each detail.crew as r (r.role)}
            <tr class="border-t border-[var(--ds-border)] align-top">
              <td class="px-3 py-2">
                {r.name}
                {#if r.negotiator}<Badge size="xs" variant="info">negotiator</Badge>{/if}
              </td>
              <td class="px-3 py-2 font-mono text-xs">@{r.bot_user}</td>
              <td class="px-3 py-2">
                {#if r.error}
                  <Badge size="xs" variant="danger" title={r.error}>error</Badge>
                {:else if r.member}
                  <Badge size="xs" variant="success">yes{r.workspace_roles?.length ? ` · ${r.workspace_roles.join(', ')}` : ''}</Badge>
                {:else}
                  <Badge size="xs" variant="warning">not added</Badge>
                {/if}
              </td>
              <td class="px-3 py-2">
                {#if r.items.length}
                  <ul class="flex flex-col gap-0.5">
                    {#each r.items as it (it.id)}
                      <li class="flex flex-wrap items-center gap-2">
                        <a class="font-mono text-xs underline" href={it.url} target="_blank" rel="noopener noreferrer">{it.key}</a>
                        <span class="truncate">{it.title}</span>
                        {#if it.status}<Badge size="xs">{it.status}</Badge>{/if}
                      </li>
                    {/each}
                  </ul>
                {:else}
                  <span class="text-[var(--ds-text-subtle)]">—</span>
                {/if}
              </td>
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
    {#if members < detail.crew.length}
      <p class="mt-2 text-xs text-[var(--ds-text-subtle)]">
        Agents that are not added yet cannot be assigned work here. Create their Windshift users and add them to the
        workspace (see <code>crew doctor</code>).
      </p>
    {/if}

    <h3 class="mt-6 mb-2 text-base font-semibold">Negotiations</h3>
    {#if detail.room_list.length}
      <ul class="flex flex-wrap gap-2">
        {#each detail.room_list as room (room.key)}
          <li>
            <Button size="small" onclick={() => onOpenRoom(room.key)}>
              <span class="font-mono text-xs">{room.key}</span>&nbsp;{room.title}
              {#if room.status === 'approved'}&nbsp;<Badge size="xs" variant="success">approved</Badge>{/if}
            </Button>
          </li>
        {/each}
      </ul>
    {:else}
      <p class="text-sm text-[var(--ds-text-subtle)]">No negotiation rooms in this workspace yet.</p>
    {/if}

    <div class="mt-6 mb-2 flex flex-wrap items-center justify-between gap-2">
      <h3 class="text-base font-semibold">Windshift agents</h3>
      <div class="flex gap-2">
        <Button size="small" href={detail.links.agents} target="_blank" icon={IconRobot} dataTestid="crew-ws-agents">Manage agents</Button>
        <Button size="small" variant="primary" href={detail.links.new_agent} target="_blank" icon={IconPlus} dataTestid="crew-ws-new-agent">
          New agent
        </Button>
      </div>
    </div>
    <p class="text-xs text-[var(--ds-text-subtle)]">
      Windshift's own agents (Agent Studio) run inside Windshift and can work alongside the crew. Their definitions are
      managed in Windshift; the crew shows their recent runs in this workspace.
    </p>
    {#if detail.windshift_agents.error}
      <div class="mt-2"><AlertBox type="warning" message="Agent runs unavailable: {detail.windshift_agents.error}" /></div>
    {:else if detail.windshift_agents.runs.length === 0}
      <p class="mt-2 text-sm text-[var(--ds-text-subtle)]">No Windshift agent runs in this workspace yet.</p>
    {:else}
      <div class="mt-2 overflow-x-auto rounded border border-[var(--ds-border)]">
        <table class="w-full text-left text-sm" data-testid="crew-ws-agent-runs">
          <thead class="text-xs text-[var(--ds-text-subtle)]">
            <tr>
              <th class="px-3 py-2">Run</th>
              <th class="px-3 py-2">Status</th>
              <th class="px-3 py-2">Kind</th>
              <th class="px-3 py-2">Item</th>
              <th class="px-3 py-2">Queued</th>
              <th class="px-3 py-2">Ended</th>
            </tr>
          </thead>
          <tbody>
            {#each detail.windshift_agents.runs as run (run.id)}
              <tr class="border-t border-[var(--ds-border)]">
                <td class="px-3 py-2 font-mono text-xs">#{run.id}</td>
                <td class="px-3 py-2"><Badge size="xs" variant={runVariant(run.status)} title={run.error || undefined}>{run.status}</Badge></td>
                <td class="px-3 py-2">{run.job_kind || '—'}</td>
                <td class="px-3 py-2">
                  {#if run.item_url}<a class="underline" href={run.item_url} target="_blank" rel="noopener noreferrer">#{run.item_id}</a>{:else}—{/if}
                </td>
                <td class="px-3 py-2 text-xs">{formatTime(run.queued_at)}</td>
                <td class="px-3 py-2 text-xs">{formatTime(run.ended_at)}</td>
              </tr>
            {/each}
          </tbody>
        </table>
      </div>
    {/if}
  {/if}
{/if}
