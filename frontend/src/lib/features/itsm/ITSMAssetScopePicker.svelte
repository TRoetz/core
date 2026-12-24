<script>
  import { t } from '../../stores/i18n.svelte.js';

  // Multi-select keyword picker used by the ticket-type CMDB scope editors:
  // chips for the selected asset types / categories plus a debounced search
  // dropdown fed by the caller's option loader.
  let {
    /** @type {string} */
    label,
    /** @type {Array<Record<string, any>>} */
    selected = $bindable([]),
    /** @type {(q: string) => Promise<Array<Record<string, any>>>} */
    search,
    /** @type {string} */
    testid,
  } = $props();

  let query = $state('');
  /** @type {Array<Record<string, any>>} */
  let options = $state([]);
  let open = $state(false);
  let timer = 0;

  async function loadOptions() {
    try {
      options = (await search(query.trim())) ?? [];
    } catch {
      options = [];
    }
    open = options.length > 0;
  }

  function onInput(value) {
    query = value;
    clearTimeout(timer);
    timer = setTimeout(loadOptions, 250);
  }

  function pick(opt) {
    if (!selected.some((s) => s.id === opt.id)) {
      selected = [...selected, opt];
    }
    query = '';
    options = [];
    open = false;
  }

  function remove(id) {
    selected = selected.filter((s) => s.id !== id);
  }

  // Dropdown entries that are not already selected as chips.
  const available = $derived(options.filter((o) => !selected.some((s) => s.id === o.id)));
</script>

<div>
  <label class="mb-1 block text-sm font-medium" style="color: var(--ds-text-subtle);">
    {label}
  </label>
  {#if selected.length > 0}
    <div class="flex flex-wrap gap-1" data-testid="{testid}-chips">
      {#each selected as sel (sel.id)}
        <button
          type="button"
          class="inline-flex items-center gap-1 rounded-full border px-2 py-0.5 text-xs"
          style="border-color: var(--ds-border); color: var(--ds-text);"
          onclick={() => remove(sel.id)}
          data-testid="{testid}-chip"
        >
          {sel.name}
          {#if sel.set_name}
            <span style="color: var(--ds-text-subtle);">· {sel.set_name}</span>
          {/if}
          <span aria-hidden="true">×</span>
        </button>
      {/each}
    </div>
  {/if}
  <div class="relative mt-1">
    <input
      class="w-full rounded-md border px-3 py-2 text-sm"
      style="border-color: var(--ds-border); background-color: var(--ds-background); color: var(--ds-text);"
      value={query}
      oninput={(e) => onInput(e.currentTarget.value)}
      onfocus={loadOptions}
      placeholder={t('itsm.scopeSearchPlaceholder')}
      data-testid="{testid}-input"
    />
    {#if open && available.length > 0}
      <ul
        class="absolute z-10 mt-1 max-h-48 w-full overflow-y-auto rounded-md border shadow-lg"
        style="border-color: var(--ds-border); background-color: var(--ds-background);"
        data-testid="{testid}-results"
      >
        {#each available as opt (opt.id)}
          <li>
            <button
              type="button"
              class="block w-full px-3 py-2 text-left text-sm hover:bg-[var(--ds-background-neutral-hovered,#f3f4f6)]"
              style="color: var(--ds-text);"
              onclick={() => pick(opt)}
            >
              <span class="font-medium">{opt.name}</span>
              {#if opt.set_name}
                <span class="block text-xs" style="color: var(--ds-text-subtle);">{opt.set_name}</span>
              {/if}
            </button>
          </li>
        {/each}
      </ul>
    {/if}
  </div>
</div>