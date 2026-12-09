<script>
  // One crew member's agent session: xterm output streamed over SSE (with
  // replay), inline answers to approvals and questions, and a composer for
  // prompt / steer / follow-up / abort.
  import { onDestroy, onMount } from 'svelte';
  import { useResizeObserver } from 'runed';
  import IconPlayerStop from '@tabler/icons-svelte-runes/icons/player-stop';
  import IconHandStop from '@tabler/icons-svelte-runes/icons/hand-stop';
  import AlertBox from '../lib/components/AlertBox.svelte';
  import Badge from '../lib/components/Badge.svelte';
  import Button from '../lib/components/Button.svelte';
  import Checkbox from '../lib/components/Checkbox.svelte';
  import Input from '../lib/components/Input.svelte';
  import NativeSelect from '../lib/components/NativeSelect.svelte';
  import Textarea from '../lib/components/Textarea.svelte';
  import {
    applyPending,
    buildAnswer,
    composerKinds,
    crewApi,
    renderTerminalEvent,
    requestDefaults,
    terminalStatus,
  } from './api.js';

  let { info, onStopped = () => {} } = $props();

  let container = $state(null);
  let status = $state(info.status);
  let pending = $state([]);
  let answers = $state({});
  let draft = $state('');
  let kind = $state('prompt');
  let showThinking = $state(false);
  let sending = $state(false);
  let error = $state('');
  let term;
  let fit;
  let source;

  const kinds = $derived(composerKinds(status));
  const ended = $derived(status === 'exited');
  $effect(() => {
    if (!kinds.find((k) => k.kind === kind)?.enabled) kind = 'prompt';
  });

  function answerState(req) {
    if (!answers[req.id]) answers[req.id] = { value: req.options?.[0] ?? '', data: requestDefaults(req) };
    return answers[req.id];
  }

  function handle(e) {
    const out = renderTerminalEvent(e, { showThinking });
    if (out) term?.write(out);
    pending = applyPending(pending, e);
    const s = terminalStatus(e);
    if (s) status = s;
  }

  function connect() {
    source?.close();
    source = new EventSource(crewApi.terminalEventsUrl(info.id));
    source.addEventListener('reset', () => {
      term?.reset();
      pending = [];
    });
    source.addEventListener('end', () => {
      status = 'exited';
      source.close();
    });
    source.onmessage = (m) => {
      try {
        handle(JSON.parse(m.data));
      } catch {
        // Ignore malformed frames; the next replay restores the view.
      }
    };
  }

  onMount(async () => {
    const [{ Terminal }, { FitAddon }] = await Promise.all([import('@xterm/xterm'), import('@xterm/addon-fit')]);
    term = new Terminal({
      convertEol: false,
      disableStdin: true,
      cursorBlink: false,
      scrollback: 10000,
      fontSize: 13,
      fontFamily: "'JetBrains Mono', 'Fira Code', 'Cascadia Code', Menlo, Monaco, 'Courier New', monospace",
      theme: {
        background: '#1a1b26',
        foreground: '#c0caf5',
        cursor: '#1a1b26',
        selectionBackground: '#33467c',
        red: '#f7768e',
        green: '#9ece6a',
        yellow: '#e0af68',
        blue: '#7aa2f7',
        magenta: '#bb9af7',
        cyan: '#7dcfff',
      },
    });
    fit = new FitAddon();
    term.loadAddon(fit);
    term.open(container);
    fit.fit();
    connect();
  });

  onDestroy(() => {
    source?.close();
    term?.dispose();
  });

  useResizeObserver(
    () => container,
    () => {
      try {
        fit?.fit();
      } catch {
        // Hidden container.
      }
    },
  );

  async function send(k = kind) {
    if (k !== 'abort' && !draft.trim()) return;
    sending = true;
    error = '';
    try {
      await crewApi.terminalInput(info.id, k, k === 'abort' ? '' : draft);
      if (k !== 'abort') draft = '';
    } catch (e) {
      error = e.message;
    } finally {
      sending = false;
    }
  }

  async function reply(req, opts) {
    error = '';
    try {
      await crewApi.answer(info.id, buildAnswer(req, opts));
    } catch (e) {
      error = e.message;
    }
  }

  async function stop() {
    try {
      await crewApi.stopTerminal(info.id);
      onStopped(info.id);
    } catch (e) {
      error = e.message;
    }
  }

  function onKey(e) {
    if (e.key === 'Enter' && (e.ctrlKey || e.metaKey)) {
      e.preventDefault();
      send();
    }
  }
</script>

<section class="flex flex-col gap-3" aria-label="Terminal of {info.name}" data-testid="crew-agent-terminal">
  <header class="flex flex-wrap items-center justify-between gap-2">
    <div class="min-w-0">
      <h2 class="text-base font-semibold">{info.name}</h2>
      <div class="mt-1 flex flex-wrap items-center gap-1 text-xs text-[var(--ds-text-subtle)]">
        <Badge size="xs" variant={ended ? 'neutral' : status === 'working' ? 'info' : 'success'}>{status}</Badge>
        <Badge size="xs">{info.adapter}{info.model ? ` · ${info.model}` : ''}</Badge>
        {#if info.workspace}<Badge size="xs">{info.workspace}</Badge>{/if}
        <span class="font-mono" title="Working directory">{info.work_dir}</span>
      </div>
    </div>
    <div class="flex items-center gap-2">
      <Checkbox id="crew-show-thinking-{info.id}" size="small" bind:checked={showThinking} label="Thinking" onchange={connect} />
      <Button size="small" variant="default" icon={IconHandStop} onclick={() => send('abort')} disabled={ended || status !== 'working'}>
        Abort turn
      </Button>
      <Button size="small" variant="danger" icon={IconPlayerStop} onclick={stop} dataTestid="crew-stop-terminal">
        {ended ? 'Close' : 'Stop'}
      </Button>
    </div>
  </header>

  {#if info.skills?.length}
    <div class="flex flex-wrap items-center gap-1 text-xs">
      <span class="text-[var(--ds-text-subtle)]">Skills:</span>
      {#each info.skills as s (s)}<Badge size="xs">{s}</Badge>{/each}
    </div>
  {/if}

  <div class="h-[28rem] overflow-hidden rounded bg-[#1a1b26] p-2" bind:this={container}></div>

  {#each pending as req (req.id)}
    {@const st = answerState(req)}
    <div class="rounded border border-[var(--ds-border-warning,var(--ds-border))] p-3" data-testid="crew-pending-request" role="group" aria-label={req.title}>
      <div class="flex items-center gap-2">
        <Badge size="xs" variant={req.approval ? 'warning' : 'info'}>{req.approval ? 'Approval' : req.kind}</Badge>
        <h3 class="text-sm font-semibold">{req.title || 'The agent asks'}</h3>
      </div>
      {#if req.message}<pre class="mt-2 whitespace-pre-wrap text-xs">{req.message}</pre>{/if}
      <div class="mt-2 flex flex-wrap items-end gap-2">
        {#if req.kind === 'select'}
          {#each req.options as o (o)}
            <Button size="small" variant={/deny|reject|no/i.test(o) ? 'default' : 'primary'} onclick={() => reply(req, { value: o })}>{o}</Button>
          {/each}
        {:else if req.kind === 'confirm'}
          <Button size="small" variant="primary" onclick={() => reply(req, { confirmed: true })}>Yes</Button>
          <Button size="small" variant="default" onclick={() => reply(req, { confirmed: false })}>No</Button>
        {:else if req.kind === 'form'}
          <div class="grid w-full gap-2 md:grid-cols-2">
            {#each req.fields ?? [] as f (f.name)}
              <div>
                {#if f.type === 'checkbox'}
                  <Checkbox
                    id="crew-f-{req.id}-{f.name}"
                    label={f.label || f.name}
                    checked={st.data[f.name] !== ''}
                    onchange={(on) => (st.data[f.name] = on ? f.value || 'on' : '')}
                  />
                {:else}
                  <label class="mb-1 block text-xs font-medium" for="crew-f-{req.id}-{f.name}">{f.label || f.name}{f.required ? ' *' : ''}</label>
                  {#if f.type === 'select' || f.type === 'radio'}
                    <NativeSelect id="crew-f-{req.id}-{f.name}" size="small" bind:value={st.data[f.name]} options={f.options.map((o) => ({ value: o, label: o }))} />
                  {:else if f.type === 'textarea'}
                    <Textarea id="crew-f-{req.id}-{f.name}" rows={3} bind:value={st.data[f.name]} />
                  {:else}
                    <Input id="crew-f-{req.id}-{f.name}" size="small" bind:value={st.data[f.name]} />
                  {/if}
                {/if}
              </div>
            {/each}
          </div>
          <Button size="small" variant="primary" onclick={() => reply(req, { data: { ...st.data } })}>Submit</Button>
        {:else}
          <div class="min-w-64 flex-1">
            {#if req.kind === 'editor'}
              <Textarea rows={4} bind:value={st.value} aria-label="Answer" />
            {:else}
              <Input size="small" bind:value={st.value} ariaLabel="Answer" />
            {/if}
          </div>
          <Button size="small" variant="primary" onclick={() => reply(req, { value: st.value })}>Answer</Button>
        {/if}
        <Button size="small" variant="ghost" onclick={() => reply(req, { cancelled: true })}>Dismiss</Button>
      </div>
    </div>
  {/each}

  {#if error}<AlertBox type="error" message={error} />{/if}

  {#if !ended}
    <div class="rounded border border-[var(--ds-border)] p-3">
      <Textarea
        rows={3}
        bind:value={draft}
        onkeydown={onKey}
        placeholder={status === 'working' ? 'Steer the agent, or queue a follow-up (Ctrl+Enter to send)' : 'Give the agent a task (Ctrl+Enter to send)'}
        data-testid="crew-terminal-composer"
      />
      <div class="mt-2 flex flex-wrap items-center justify-between gap-2">
        <div class="flex gap-1">
          {#each kinds as k (k.kind)}
            <Button size="small" variant={kind === k.kind ? 'selected' : 'default'} pressed={kind === k.kind} disabled={!k.enabled} onclick={() => (kind = k.kind)}>
              {k.label}
            </Button>
          {/each}
        </div>
        <Button size="small" variant="primary" onclick={() => send()} loading={sending} disabled={!draft.trim()}>Send</Button>
      </div>
    </div>
  {/if}
</section>
