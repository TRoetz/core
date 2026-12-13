<script>
  // AWP view: the projects this crew syncs into AgenticWorkPlatform, and the agent
  // catalog the crew roles land in. Sync pushes the current crew configuration to
  // AWP on demand; `crew serve` also syncs agents best-effort at start when the
  // integration is enabled, so roles configured in crew go live after a restart.
  import AlertBox from '../lib/components/AlertBox.svelte';
  import Badge from '../lib/components/Badge.svelte';
  import Button from '../lib/components/Button.svelte';
  import Card from '../lib/components/Card.svelte';
  import EmptyState from '../lib/components/EmptyState.svelte';
  import IconRefresh from '@tabler/icons-svelte-runes/icons/refresh';
  import IconSparkles from '@tabler/icons-svelte-runes/icons/sparkles';
  import { crewApi } from './api.js';

  let projects = $state([]);
  let agents = $state([]);
  let error = $state('');
  let info = $state('');
  let loading = $state(true);
  let syncing = $state('');
  let autopilot = $state(null);
  let autopilotBusy = $state(false);

  async function loadAutopilot() {
    try {
      const a = await crewApi.awpAutopilot();
      autopilot = a?.enabled ?? false;
    } catch {
      // Integration disabled or AWP unreachable: hide the card, keep the panel usable.
      autopilot = null;
    }
  }

  async function setAutopilot(enabled) {
    autopilotBusy = true;
    error = '';
    info = '';
    try {
      const r = await crewApi.awpSetAutopilot(enabled);
      autopilot = r?.enabled ?? enabled;
      info = `Autopilot ${autopilot ? 'enabled' : 'disabled'} on AgenticWorkPlatform.`;
    } catch (e) {
      error = e.message;
    } finally {
      autopilotBusy = false;
    }
  }

  async function load() {
    loading = true;
    error = '';
    try {
      const [p, a] = await Promise.all([crewApi.awpProjects(), crewApi.awpAgents()]);
      projects = p ?? [];
      agents = a ?? [];
    } catch (e) {
      // Service errors (integration disabled, AWP unreachable) surface as-is.
      error = e.message;
    } finally {
      loading = false;
    }
  }

  async function sync(kind) {
    syncing = kind;
    error = '';
    info = '';
    try {
      const results = kind === 'projects' ? await crewApi.awpSync() : await crewApi.awpSyncAgents();
      const done = (results ?? []).filter((r) => ['synced', 'created', 'matched'].includes(r.status)).length;
      info = `${kind === 'projects' ? 'Projects' : 'Agents'} synced: ${done}/${(results ?? []).length}`;
      await load();
    } catch (e) {
      error = e.message;
    } finally {
      syncing = '';
    }
  }

  $effect(() => {
    load();
    loadAutopilot();
  });
</script>

<div class="space-y-8">
  {#if error}
    <AlertBox type="error" message={error} />
  {/if}
  {#if info}
    <p class="text-sm text-[var(--ds-text-subtle)]" aria-live="polite">{info}</p>
  {/if}

  {#if autopilot !== null}
    <section aria-label="Autopilot">
      <Card padding="none">
        <div class="flex flex-wrap items-center justify-between gap-3 p-4">
          <div>
            <h2 class="text-base font-semibold">Autopilot</h2>
            <p class="text-sm text-[var(--ds-text-subtle)]">
              When on, AgenticWorkPlatform auto-resolves eligible approval gates under the reserved autopilot
              identity so orchestrated runs continue without a human. Scoped agent grants still apply.
            </p>
          </div>
          <div class="flex items-center gap-3">
            <Badge variant={autopilot ? 'success' : 'neutral'} size="xs">{autopilot ? 'on' : 'off'}</Badge>
            <label class="flex items-center gap-2 text-sm">
              <input
                type="checkbox"
                checked={autopilot}
                disabled={autopilotBusy}
                onchange={(e) => setAutopilot(e.currentTarget.checked)}
                dataTestid="crew-awp-autopilot"
              />
              Enable autopilot
            </label>
          </div>
        </div>
      </Card>
    </section>
  {/if}

  <section aria-label="AWP projects">
    <div class="mb-3 flex items-center justify-between">
      <div>
        <h2 class="text-base font-semibold">AWP projects</h2>
        <p class="text-sm text-[var(--ds-text-subtle)]">Crew workspaces mirrored into AgenticWorkPlatform.</p>
      </div>
      <Button onclick={() => sync('projects')} disabled={syncing !== ''} icon={IconRefresh} size="small">
        {syncing === 'projects' ? 'Syncing…' : 'Sync projects'}
      </Button>
    </div>
    {#if loading}
      <p class="text-sm text-[var(--ds-text-subtle)]" aria-live="polite">Loading…</p>
    {:else if projects.length === 0}
      <EmptyState title="No AWP projects" description="Sync your crew projects to AgenticWorkPlatform to see them here." />
    {:else}
      <Card padding="none">
        <table class="w-full text-sm">
          <thead>
            <tr class="border-b border-[var(--ds-border)] text-left text-[var(--ds-text-subtle)]">
              <th class="px-4 py-2 font-medium">Project</th>
              <th class="px-4 py-2 font-medium">Description</th>
              <th class="px-4 py-2 font-medium">AWP id</th>
            </tr>
          </thead>
          <tbody>
            {#each projects as p (p.id)}
              <tr class="border-b border-[var(--ds-border)] last:border-b-0">
                <td class="px-4 py-2 font-medium">{p.name}</td>
                <td class="px-4 py-2 text-[var(--ds-text-subtle)]">{p.description || '—'}</td>
                <td class="px-4 py-2"><code class="text-xs">{p.id}</code></td>
              </tr>
            {/each}
          </tbody>
        </table>
      </Card>
    {/if}
  </section>

  <section aria-label="Agent catalog">
    <div class="mb-3 flex items-center justify-between">
      <div>
        <h2 class="text-base font-semibold">Agents</h2>
        <p class="text-sm text-[var(--ds-text-subtle)]">
          Crew roles synced into AWP's agent catalog — orchestrated runs can assign work packages to them.
        </p>
      </div>
      <Button onclick={() => sync('agents')} disabled={syncing !== ''} icon={IconRefresh} size="small">
        {syncing === 'agents' ? 'Syncing…' : 'Sync agents'}
      </Button>
    </div>
    {#if loading}
      <p class="text-sm text-[var(--ds-text-subtle)]" aria-live="polite">Loading…</p>
    {:else if agents.length === 0}
      <EmptyState title="No agent roles" description="The crew role catalog is empty." />
    {:else}
      <Card padding="none">
        <table class="w-full text-sm">
          <thead>
            <tr class="border-b border-[var(--ds-border)] text-left text-[var(--ds-text-subtle)]">
              <th class="px-4 py-2 font-medium">Role</th>
              <th class="px-4 py-2 font-medium">Key</th>
              <th class="px-4 py-2 font-medium">Executor</th>
              <th class="px-4 py-2 font-medium">AWP catalog</th>
            </tr>
          </thead>
          <tbody>
            {#each agents as a (a.key)}
              <tr class="border-b border-[var(--ds-border)] last:border-b-0">
                <td class="px-4 py-2">
                  <span class="font-medium">{a.name}</span>
                  {#if a.designs}
                    <IconSparkles class="ml-1 inline w-3.5 h-3.5 text-[var(--ds-text-subtle)]" />
                  {/if}
                </td>
                <td class="px-4 py-2"><code class="text-xs">{a.key}</code></td>
                <td class="px-4 py-2"><Badge variant="info" size="xs">{a.executor}</Badge></td>
                <td class="px-4 py-2">
                  {#if a.inAWP}
                    <Badge variant="success" size="xs">in AWP · {a.source}</Badge>
                    <span class="ml-2 text-xs text-[var(--ds-text-subtle)]">
                      {a.updatedAt ? a.updatedAt.slice(0, 16).replace('T', ' ') : ''}
                    </span>
                  {:else}
                    <Badge variant="neutral" size="xs">not synced</Badge>
                  {/if}
                </td>
              </tr>
            {/each}
          </tbody>
        </table>
      </Card>
    {/if}
  </section>
</div>