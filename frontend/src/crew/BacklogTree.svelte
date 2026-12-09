<script>
  // Initiatives and epics of a workspace as a tree. Each item can become a
  // negotiation room, and items above the bottom portfolio level can get children.
  import ChevronDown from '@lucide/svelte/icons/chevron-down';
  import ChevronRight from '@lucide/svelte/icons/chevron-right';
  import ExternalLink from '@lucide/svelte/icons/external-link';
  import MessageSquare from '@lucide/svelte/icons/message-square';
  import Plus from '@lucide/svelte/icons/plus';
  import Badge from '../lib/components/Badge.svelte';
  import Spinner from '../lib/components/Spinner.svelte';
  import { typesBelow } from './api.js';

  let { items = [], types = [], selectedRoom = '', busyKey = '', onDiscuss, onAddChild } = $props();

  let collapsed = $state({});

  function childLabel(item) {
    const below = typesBelow(types, item.level);
    return below.length === 1 ? below[0].name : below.length ? 'child' : '';
  }
</script>

{#snippet node(item, depth)}
  {@const child = childLabel(item)}
  {@const open = !collapsed[item.key]}
  <li>
    <div
      class="group flex items-center gap-1 rounded px-1 py-1 text-sm hover:bg-[var(--ds-background-neutral-hovered)]
        {item.room && item.room === selectedRoom ? 'bg-[var(--ds-background-neutral-hovered)]' : ''}"
      style="padding-left: {depth * 1.25 + 0.25}rem"
    >
      {#if item.children?.length}
        <button
          type="button"
          class="flex h-5 w-5 shrink-0 items-center justify-center rounded text-[var(--ds-text-subtle)]"
          onclick={() => (collapsed[item.key] = open)}
          aria-label={open ? `Collapse ${item.key}` : `Expand ${item.key}`}
          aria-expanded={open}
        >
          {#if open}<ChevronDown class="h-4 w-4" />{:else}<ChevronRight class="h-4 w-4" />{/if}
        </button>
      {:else}
        <span class="w-5 shrink-0"></span>
      {/if}
      <div class="min-w-0 flex-1">
        <div class="flex items-center gap-2">
          <span class="font-mono text-xs text-[var(--ds-text-subtle)]">{item.key}</span>
          {#if item.type}<Badge size="xs" variant={item.level === 0 ? 'info' : 'neutral'}>{item.type}</Badge>{/if}
          {#if item.room}<Badge size="xs" variant="success">room</Badge>{/if}
        </div>
        <div class="truncate" title={item.title}>{item.title}</div>
        {#if item.status}<div class="text-xs text-[var(--ds-text-subtle)]">{item.status}</div>{/if}
      </div>
      <div class="flex shrink-0 items-center gap-0.5">
        {#if busyKey === item.key}
          <span class="flex h-7 w-7 items-center justify-center"><Spinner size="sm" /></span>
        {:else}
          <button
            type="button"
            class="icon-btn {item.room && item.room === selectedRoom ? 'icon-btn-on' : ''}"
            onclick={() => onDiscuss(item)}
            title={item.room ? `Open the negotiation on ${item.key}` : `Discuss ${item.key} with the crew`}
            aria-label={item.room ? `Open the negotiation on ${item.key}` : `Discuss ${item.key} with the crew`}
            data-testid="crew-discuss-{item.key}"
          >
            <MessageSquare class="h-4 w-4" />
          </button>
        {/if}
        {#if child}
          <button
            type="button"
            class="icon-btn"
            onclick={() => onAddChild(item)}
            title="New {child} under {item.key}"
            aria-label="New {child} under {item.key}"
            data-testid="crew-add-child-{item.key}"
          >
            <Plus class="h-4 w-4" />
          </button>
        {/if}
        {#if item.url}
          <a
            class="icon-btn"
            href={item.url}
            target="_blank"
            rel="noopener noreferrer"
            title="Open {item.key} in Windshift"
            aria-label="Open {item.key} in Windshift"
          >
            <ExternalLink class="h-4 w-4" />
          </a>
        {/if}
      </div>
    </div>
    {#if open && item.children?.length}
      <ul>
        {#each item.children as c (c.key)}
          {@render node(c, depth + 1)}
        {/each}
      </ul>
    {/if}
  </li>
{/snippet}

<ul class="flex flex-col" data-testid="crew-backlog">
  {#each items as item (item.key)}
    {@render node(item, 0)}
  {/each}
</ul>

<style>
  .icon-btn {
    display: inline-flex;
    height: 1.75rem;
    width: 1.75rem;
    align-items: center;
    justify-content: center;
    border-radius: 0.25rem;
    color: var(--ds-text-subtle);
  }
  .icon-btn:hover {
    background: var(--ds-background-neutral-hovered);
    color: var(--ds-text);
  }
  .icon-btn:focus-visible {
    outline: 2px solid var(--ds-border-focused);
  }
  .icon-btn-on {
    background: var(--ds-interactive);
    color: white;
  }
</style>