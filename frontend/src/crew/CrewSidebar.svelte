<script>
  // Crew's main menu, built from the same pieces as Windshift's MainSidebar
  // (ScrollableSidebar, NavLink, themed-nav styles) so both apps look alike.
  import ScrollableSidebar from '../lib/layout/ScrollableSidebar.svelte';
  import NavLink from '../lib/layout/NavLink.svelte';
  import Tooltip from '../lib/components/Tooltip.svelte';
  import IconLayoutSidebarLeftExpand from '@tabler/icons-svelte-runes/icons/layout-sidebar-left-expand';
  import IconLayoutSidebarLeftCollapse from '@tabler/icons-svelte-runes/icons/layout-sidebar-left-collapse';
  import IconExternalLink from '@tabler/icons-svelte-runes/icons/external-link';
  import logoUrl from '../../public/windshift-3.svg';

  let { items = [], activeTab = $bindable(), expanded = $bindable(true), windshiftUrl = '' } = $props();
</script>

{#snippet header()}
  <Tooltip content="Windshift Crew" placement="right" disabled={expanded}>
    <div class="flex items-center {expanded ? 'justify-start px-3' : 'justify-center'} w-full h-10 mb-2">
      <img src={logoUrl} alt="Windshift Crew" class="w-8 h-8 flex-shrink-0" />
      {#if expanded}<span class="ml-3 font-semibold text-sm whitespace-nowrap truncate">Windshift Crew</span>{/if}
    </div>
  </Tooltip>
{/snippet}

{#snippet footer()}
  <div class="flex flex-col items-stretch px-2.5 space-y-1 pt-2">
    <button
      data-testid="crew-nav-toggle"
      onclick={() => (expanded = !expanded)}
      class="flex items-center {expanded ? 'justify-start px-3' : 'justify-center'} w-full h-10 mb-2 rounded cursor-pointer nav-button"
      aria-label={expanded ? 'Collapse' : 'Expand'}
    >
      {#if expanded}
        <IconLayoutSidebarLeftCollapse class="w-5 h-5 flex-shrink-0" />
        <span class="ml-3 text-sm whitespace-nowrap">Collapse</span>
      {:else}
        <IconLayoutSidebarLeftExpand class="w-5 h-5" />
      {/if}
    </button>
    {#if windshiftUrl}
      <NavLink icon={IconExternalLink} label="Open Windshift" href={windshiftUrl} {expanded} />
    {/if}
  </div>
{/snippet}

<ScrollableSidebar
  as="nav"
  class="crew-sidebar {expanded ? 'w-[200px]' : 'w-16'} shadow-lg border-r py-4 fixed inset-y-0 left-0 z-40 themed-nav transition-[width] duration-200 motion-reduce:transition-none"
  style="border-color: var(--ds-border);"
  data-testid="crew-sidebar"
  aria-label="Crew navigation"
  {header}
  {footer}
>
  <div class="flex flex-col items-stretch px-2.5 space-y-1 py-4">
    {#each items as item (item.id)}
      <NavLink
        id="crew-nav-{item.id}"
        icon={item.icon}
        label={item.label}
        isActive={activeTab === item.id}
        {expanded}
        onclick={() => (activeTab = item.id)}
      />
    {/each}
  </div>
</ScrollableSidebar>

<style>
  :global(html) {
    --nav-bg-color: var(--ds-surface-raised);
    --nav-text-color: var(--ds-text);
  }

  :global(.crew-sidebar) {
    height: 100dvh;
    --scrollable-sidebar-fade-color: var(--nav-bg-color);
  }

  :global(.themed-nav) {
    background-color: var(--nav-bg-color);
    color: var(--nav-text-color);
  }

  :global(.themed-nav .nav-button) {
    color: var(--nav-text-color);
    position: relative;
    transition: background-color 200ms ease;
  }

  :global(.themed-nav .nav-button:hover) {
    background-color: var(--ds-background-neutral-hovered);
  }
</style>
