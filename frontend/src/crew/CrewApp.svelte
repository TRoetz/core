<script>
  import AlertBox from '../lib/components/AlertBox.svelte';
  import Badge from '../lib/components/Badge.svelte';
  import Card from '../lib/components/Card.svelte';
  import EmptyState from '../lib/components/EmptyState.svelte';
  import CrewSidebar from './CrewSidebar.svelte';
  import NegotiatePanel from './NegotiatePanel.svelte';
  import ProjectsPanel from './ProjectsPanel.svelte';
  import TerminalsPanel from './TerminalsPanel.svelte';
  import MemberConfigModal from './MemberConfigModal.svelte';
  import AwpPanel from './AwpPanel.svelte';
  import PlanningPanel from './PlanningPanel.svelte';
  import Button from '../lib/components/Button.svelte';
  import IconSettings from '@tabler/icons-svelte-runes/icons/settings';
  import IconTerminal2 from '@tabler/icons-svelte-runes/icons/terminal-2';
  import IconFolders from '@tabler/icons-svelte-runes/icons/folders';
  import IconMessageChatbot from '@tabler/icons-svelte-runes/icons/message-chatbot';
  import IconUsersGroup from '@tabler/icons-svelte-runes/icons/users-group';
  import IconSparkles from '@tabler/icons-svelte-runes/icons/sparkles';
  import IconCloud from '@tabler/icons-svelte-runes/icons/cloud';
  import IconClipboardList from '@tabler/icons-svelte-runes/icons/clipboard-list';
  import { aiStatus, crewApi, describeTrigger, partitionRoles } from './api.js';

  const tabs = [
    { id: 'negotiate', label: 'Negotiate', icon: IconMessageChatbot },
    { id: 'projects', label: 'Workspaces', icon: IconFolders },
    { id: 'awp', label: 'AWP', icon: IconCloud },
    { id: 'planning', label: 'Planning', icon: IconClipboardList },
    { id: 'team', label: 'Team', icon: IconUsersGroup },
    { id: 'terminals', label: 'Terminals', icon: IconTerminal2 },
    { id: 'ai', label: 'AI', icon: IconSparkles },
  ];
  const tabIds = new Set(tabs.map((tab) => tab.id));
  let activeTab = $state(tabIds.has(location.hash.slice(1)) ? location.hash.slice(1) : 'negotiate');
  $effect(() => history.replaceState(null, '', `#${activeTab}`));
  let selectedRoom = $state('');
  let selectedProject = $state(null);
  let navExpanded = $state(localStorage.getItem('crew.navExpanded') !== 'false');
  $effect(() => localStorage.setItem('crew.navExpanded', String(navExpanded)));
  let roles = $state([]);
  let ai = $state({ providers: [], connections: [], roles: [] });
  let version = $state(null);
  let error = $state('');
  let loading = $state(true);
  let harness = $state(null);
  let skills = $state([]);
  let configuring = $state(null);
  let selectedTerminal = $state('');
  let terminalRole = $state('');
  const memberByRole = $derived(Object.fromEntries((harness?.members ?? []).map((m) => [m.role, m])));

  function loadHarness() {
    Promise.all([crewApi.harness(), crewApi.skills()])
      .then(([h, s]) => {
        harness = h;
        skills = s;
      })
      .catch(() => {
        harness = null;
      });
  }
  $effect(() => {
    if (activeTab === 'team') loadHarness();
  });

  const grouped = $derived(partitionRoles(roles));
  const aiByRole = $derived(Object.fromEntries(ai.roles.map((b) => [b.role, b])));
  const badgeVariant = { ok: 'success', warning: 'warning', error: 'danger' };

  $effect(() => {
    Promise.all([crewApi.roles(), crewApi.version(), crewApi.ai()])
      .then(([r, v, a]) => {
        roles = r;
        version = v;
        ai = a;
      })
      .catch((e) => {
        error = e.message;
      })
      .finally(() => {
        loading = false;
      });
  });
</script>

<div class="min-h-dvh bg-[var(--ds-surface)] text-[var(--ds-text)]">
  <CrewSidebar items={tabs} bind:activeTab bind:expanded={navExpanded} windshiftUrl={version?.windshift_url} />

  <div class="transition-[margin] duration-200 motion-reduce:transition-none" style="margin-left: {navExpanded ? 200 : 64}px">
  <header class="flex items-center justify-between border-b border-[var(--ds-border)] px-6 py-3">
    <h1 class="text-lg font-semibold">{tabs.find((tab) => tab.id === activeTab)?.label}</h1>
    {#if version}
      <div class="text-sm text-[var(--ds-text-subtle)]">
        crew {version.version} · backlog: <a class="underline" href={version.windshift_url}>{version.windshift_url}</a>
      </div>
    {/if}
  </header>

  <main class="mx-auto max-w-6xl px-6 py-6">
    {#if error}
      <div class="mt-4"><AlertBox type="error" message={error} /></div>
    {:else if loading}
      <p class="mt-6 text-sm text-[var(--ds-text-subtle)]" aria-live="polite">Loading team…</p>
    {:else if activeTab === 'negotiate'}
      <NegotiatePanel negotiators={grouped.negotiators} windshiftUrl={version?.windshift_url} bind:selected={selectedRoom} />
    {:else if activeTab === 'projects'}
      <ProjectsPanel
        bind:selected={selectedProject}
        onOpenRoom={(key) => {
          selectedRoom = key;
          activeTab = 'negotiate';
        }}
      />
    {:else if activeTab === 'awp'}
      <AwpPanel />
    {:else if activeTab === 'planning'}
      <PlanningPanel />
    {:else if activeTab === 'terminals'}
      <TerminalsPanel bind:selected={selectedTerminal} bind:startRole={terminalRole} />
    {:else if activeTab === 'ai'}
      <p class="mt-6 text-sm text-[var(--ds-text-subtle)]">
        Connections use the same providers and settings as Windshift's Admin → AI connections. Configure them in
        <code>crew.yaml</code> under <code>ai.connections</code>, and point a role at its own connection with
        <code>roles.&lt;role&gt;.ai.connection</code>. Without connections, every role uses Windshift's own AI
        assistant through the crew token (scope <code>ai:chat</code>).
      </p>
      {#if ai.connections.length === 0}
        <div class="mt-4">
          <EmptyState title="No AI connections" description="Add ai.connections to crew.yaml, or let roles use Windshift's own AI." />
        </div>
      {:else}
        <h2 class="mt-6 mb-3 text-base font-semibold">Roles</h2>
        <div class="overflow-x-auto rounded border border-[var(--ds-border)]">
          <table class="w-full text-left text-sm" data-testid="crew-ai-roles">
            <thead class="text-xs text-[var(--ds-text-subtle)]">
              <tr>
                <th class="px-3 py-2">Role</th>
                <th class="px-3 py-2">Connection</th>
                <th class="px-3 py-2">Provider</th>
                <th class="px-3 py-2">Model</th>
                <th class="px-3 py-2">Status</th>
              </tr>
            </thead>
            <tbody>
              {#each ai.roles as b (b.role)}
                {@const status = aiStatus(b)}
                <tr class="border-t border-[var(--ds-border)]">
                  <td class="px-3 py-2">{roles.find((r) => r.key === b.role)?.name ?? b.role}</td>
                  <td class="px-3 py-2">{b.connection || '-'}</td>
                  <td class="px-3 py-2">{b.provider_name || b.provider_type || '-'}</td>
                  <td class="px-3 py-2">{b.model || '-'}</td>
                  <td class="px-3 py-2"><Badge size="xs" variant={badgeVariant[status.level]}>{status.text}</Badge></td>
                </tr>
              {/each}
            </tbody>
          </table>
        </div>
        <h2 class="mt-6 mb-3 text-base font-semibold">Connections</h2>
        <div class="grid gap-4 md:grid-cols-2 lg:grid-cols-3">
          {#each ai.connections as c (c.connection)}
            {@const status = aiStatus(c)}
            <Card>
              <div class="flex flex-col gap-2 p-4">
                <div class="flex items-center justify-between">
                  <h3 class="font-semibold">{c.connection}</h3>
                  <Badge size="xs" variant={badgeVariant[status.level]}>{status.text}</Badge>
                </div>
                <div class="flex flex-wrap gap-1 text-xs">
                  <Badge size="xs">{c.provider_name || c.provider_type || '?'}</Badge>
                  <Badge size="xs">{c.model || '?'}</Badge>
                  {#if c.source === 'windshift'}<Badge size="xs">from Windshift</Badge>{/if}
                  {#if c.supports_vision}<Badge size="xs">vision</Badge>{/if}
                </div>
                {#if c.base_url}<p class="text-xs text-[var(--ds-text-subtle)]">{c.base_url}</p>{/if}
              </div>
            </Card>
          {/each}
        </div>
      {/if}
    {:else}
      {#each [{ title: 'Negotiation panel', list: grouped.negotiators }, { title: 'Delivery team', list: grouped.delivery }] as group (group.title)}
        <h2 class="mt-6 mb-3 text-base font-semibold">{group.title}</h2>
        <div class="grid gap-4 md:grid-cols-2 lg:grid-cols-3">
          {#each group.list as role (role.key)}
            <Card>
              <div class="flex flex-col gap-2 p-4" data-testid="crew-role-{role.key}">
                <div class="flex items-center justify-between">
                  <h3 class="font-semibold">{role.name}</h3>
                  <Badge variant={role.repo_access === 'write' ? 'warning' : 'neutral'}>{role.executor}</Badge>
                </div>
                <p class="text-sm text-[var(--ds-text-subtle)]">{role.description}</p>
                <div class="flex flex-wrap gap-1 text-xs">
                  <Badge size="xs">@{role.bot_user}</Badge>
                  <Badge size="xs">repo: {role.repo_access}</Badge>
                  <Badge size="xs">×{role.instances}</Badge>
                  <Badge size="xs">WIP {role.wip_limit}</Badge>
                  <Badge size="xs">{role.tools.length} tools</Badge>
                  {#if aiByRole[role.key]?.model}
                    <Badge size="xs" variant={badgeVariant[aiStatus(aiByRole[role.key]).level]}>
                      {aiByRole[role.key].provider_type} · {aiByRole[role.key].model}
                    </Badge>
                  {/if}
                </div>
                {#if memberByRole[role.key]}
                  {@const m = memberByRole[role.key]}
                  <div class="flex flex-wrap gap-1 text-xs">
                    <Badge size="xs" variant={m.problem ? 'danger' : m.overridden ? 'info' : 'neutral'}>
                      {m.harness.adapter} · {m.harness.approval_mode}{m.harness.model ? ` · ${m.harness.model}` : ''}
                    </Badge>
                    {#each m.skills as s (s)}<Badge size="xs">{s}</Badge>{/each}
                  </div>
                  {#if m.problem}<p class="text-xs text-[var(--ds-text-danger)]">{m.problem}</p>{/if}
                  <div class="mt-1 flex gap-2">
                    <Button size="small" variant="default" icon={IconSettings} onclick={() => (configuring = m)} dataTestid="crew-configure-{role.key}">
                      Configure
                    </Button>
                    <Button
                      size="small"
                      variant="default"
                      icon={IconTerminal2}
                      disabled={Boolean(m.problem)}
                      onclick={() => {
                        terminalRole = role.key;
                        activeTab = 'terminals';
                      }}
                    >
                      Terminal
                    </Button>
                  </div>
                {/if}
                {#if role.triggers?.length}
                  <ul class="mt-1 list-disc pl-5 text-xs text-[var(--ds-text-subtle)]">
                    {#each role.triggers as trigger, i (i)}
                      <li>{describeTrigger(trigger)}</li>
                    {/each}
                  </ul>
                {/if}
              </div>
            </Card>
          {/each}
        </div>
      {/each}
    {/if}
  </main>
  </div>
</div>
