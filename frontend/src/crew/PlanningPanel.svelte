<script>
  // Solution planning panel: drives the AWP discovery loop (PLANNING-CONTRACT.md)
  // through the console proxy at /api/planning/*. The browser never calls AWP
  // directly; the console adds the X-Actor-Id/X-Tenant-Id headers server-side.
  import AlertBox from '../lib/components/AlertBox.svelte';
  import Badge from '../lib/components/Badge.svelte';
  import Button from '../lib/components/Button.svelte';
  import Card from '../lib/components/Card.svelte';
  import EmptyState from '../lib/components/EmptyState.svelte';
  import Input from '../lib/components/Input.svelte';
  import NativeSelect from '../lib/components/NativeSelect.svelte';
  import Textarea from '../lib/components/Textarea.svelte';
  import IconArrowLeft from '@tabler/icons-svelte-runes/icons/arrow-left';
  import { crewApi } from './api.js';

  const STAGES = [
    { stage: 1, name: 'Problem & success criteria', desc: 'who uses the system, the job it does, and the measurable outcome that defines a win' },
    { stage: 2, name: 'Constraints & tech boundaries', desc: 'non-negotiables: platforms, hosting, compliance, budgets, timelines, team skills' },
    { stage: 3, name: 'Core flows & edge cases', desc: 'happy paths first, then failure modes, concurrency, data volumes and security boundaries' },
    { stage: 4, name: 'Architecture & build plan', desc: 'options, trade-offs and a phased build plan for the stack' },
    { stage: 5, name: 'Gherkin synthesis', desc: 'accepted items synthesized into a verified Gherkin .feature contract' },
  ];
  const DETAILS = [
    { value: 'sketch', label: 'Sketch — fewest questions, summary synthesis' },
    { value: 'standard', label: 'Standard' },
    { value: 'deep', label: 'Deep — full component, data and phased plan' },
  ];
  const STATUS_VARIANT = { active: 'info', awaitingUser: 'warning', complete: 'success', finalized: 'neutral' };
  const ITEM_STATUS_VARIANT = { proposed: 'warning', accepted: 'success', revised: 'info' };
  const MAX_ATTACHMENT_BYTES = 10 * 1024 * 1024;
  const MAX_ATTACHMENTS = 20;

  let sessions = $state([]);
  let current = $state(null);
  let error = $state('');
  let busy = $state('');
  let loading = $state(false);

  let showCreate = $state(false);
  let newTitle = $state('');
  let newDetail = $state('standard');
  let newProblem = $state('');
  let newFiles = $state([]);

  let reviseItemId = $state('');
  let reviseText = $state('');
  let explainText = $state('');
  let attachmentCaption = $state('');

  // The AI's pending proposal is the latest one; its items reference session
  // items by id (or arrive inline, depending on the engine).
  const pendingProposal = $derived(
    current?.proposals?.length ? current.proposals[current.proposals.length - 1] : null,
  );
  const proposalItems = $derived((pendingProposal?.items ?? []).map(resolveItem).filter(Boolean));

  function resolveItem(ref) {
    if (ref && typeof ref === 'object') return ref;
    return (current?.items ?? []).find((i) => i.id === ref);
  }

  function fmtSize(bytes) {
    if (!Number.isFinite(bytes)) return '';
    if (bytes < 1024) return `${bytes} B`;
    if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KiB`;
    return `${(bytes / (1024 * 1024)).toFixed(1)} MiB`;
  }

  const fmtTime = (s) => (s ?? '').slice(0, 16).replace('T', ' ');

  async function load() {
    loading = true;
    error = '';
    try {
      sessions = (await crewApi.planningSessions()) ?? [];
    } catch (e) {
      // Service errors (AWP disabled/unreachable) surface as-is.
      error = e.message;
    } finally {
      loading = false;
    }
  }

  function resetProposalInputs() {
    reviseItemId = '';
    reviseText = '';
    explainText = '';
  }

  async function open(id) {
    error = '';
    try {
      current = await crewApi.planningSession(id);
      resetProposalInputs();
    } catch (e) {
      error = e.message;
    }
  }

  function close() {
    current = null;
    load();
  }

  async function createSession() {
    busy = 'create';
    error = '';
    try {
      const tooBig = newFiles.find((f) => f.size > MAX_ATTACHMENT_BYTES);
      if (tooBig) throw new Error(`${tooBig.name} exceeds the 10 MiB attachment limit`);
      const session = await crewApi.createPlanningSession({
        title: newTitle.trim(),
        detail: newDetail,
        problemStatement: newProblem.trim(),
      });
      for (const file of newFiles) {
        await crewApi.uploadPlanningAttachment(session.id, file, file.name);
      }
      showCreate = false;
      newTitle = '';
      newProblem = '';
      newFiles = [];
      await open(session.id);
    } catch (e) {
      error = e.message;
    } finally {
      busy = '';
    }
  }

  async function turn(op, extra = {}) {
    if (!current) return;
    busy = op;
    error = '';
    try {
      current = await crewApi.planningTurn(current.id, op, extra);
      resetProposalInputs();
    } catch (e) {
      error = e.message;
    } finally {
      busy = '';
    }
  }

  async function finalize() {
    if (!current) return;
    busy = 'finalize';
    error = '';
    try {
      current = await crewApi.planningFinalize(current.id);
    } catch (e) {
      error = e.message;
    } finally {
      busy = '';
    }
  }

  async function uploadAttachments(event) {
    const files = [...event.currentTarget.files];
    event.currentTarget.value = '';
    if (!files.length || !current) return;
    busy = 'upload';
    error = '';
    try {
      for (const file of files) {
        if (file.size > MAX_ATTACHMENT_BYTES) throw new Error(`${file.name} exceeds the 10 MiB attachment limit`);
        await crewApi.uploadPlanningAttachment(current.id, file, attachmentCaption.trim() || file.name);
      }
      attachmentCaption = '';
      current = await crewApi.planningSession(current.id);
    } catch (e) {
      error = e.message;
    } finally {
      busy = '';
    }
  }

  $effect(() => {
    load();
  });
</script>

<div class="space-y-6">
  {#if error}
    <AlertBox type="error" message={error} />
  {/if}

  {#if current}
    <section aria-label="Planning session">
      <div class="mb-4 flex flex-wrap items-center gap-3">
        <Button size="small" variant="default" icon={IconArrowLeft} onclick={close} dataTestid="crew-planning-back">
          Sessions
        </Button>
        <h2 class="text-base font-semibold">{current.title}</h2>
        <Badge size="xs">{current.detail}</Badge>
        <Badge size="xs" variant={STATUS_VARIANT[current.status] ?? 'neutral'}>{current.status}</Badge>
      </div>

      <ol class="flex flex-wrap gap-2" aria-label="Planning stages">
        {#each STAGES as s (s.stage)}
          {@const done = s.stage < current.stage}
          {@const active = s.stage === current.stage}
          <li
            class="rounded border px-3 py-1.5 text-xs {done
              ? 'border-[var(--ds-border-success)] text-[var(--ds-text-success)]'
              : active
                ? 'border-[var(--ds-border-focused)] bg-[var(--ds-background-neutral-hovered)] font-medium'
                : 'border-[var(--ds-border)] text-[var(--ds-text-subtle)]'}"
            aria-current={active ? 'step' : undefined}
          >
            <span class="font-semibold">{s.stage}.</span> {s.name}
          </li>
        {/each}
      </ol>

      {#if current.status === 'awaitingUser'}
        <AlertBox
          type="info"
          message="Your turn — stage {current.stage} of 5 ({current.stageName}): review the proposals below; accept, revise or explain each one. The stage advances once nothing is left in proposed state."
        />
      {:else if current.status === 'active'}
        <AlertBox type="info" message="The facilitator is drafting the next proposals — no action needed yet." />
      {:else if current.status === 'complete'}
        <AlertBox
          type="success"
          message="All five stages are resolved — Finalize renders the verified .feature contract and the architecture & build plan."
        />
      {/if}

      <details class="mt-4 rounded border border-[var(--ds-border)] p-3 text-sm">
        <summary class="cursor-pointer font-medium">How planning works</summary>
        <ol class="mt-2 space-y-1 text-[var(--ds-text-subtle)]">
          {#each STAGES as s (s.stage)}
            <li><span class="font-semibold">{s.stage}.</span> {s.name} — {s.desc}</li>
          {/each}
        </ol>
        <p class="mt-2 text-[var(--ds-text-subtle)]">
          Each stage proposes items with bracketed unknowns; you accept, revise or explain them until the stage is
          resolved, then the loop advances. Finalize unlocks only after stage 5 and renders the artifacts.
        </p>
      </details>

      {#if pendingProposal}
        <Card class="mt-6" dataTestid="crew-planning-proposal">
          <div class="space-y-3 p-4">
            <div class="flex flex-wrap items-center gap-2">
              <h3 class="text-sm font-semibold">Proposed next steps</h3>
              {#if pendingProposal.recommendAdvance}
                <Badge size="xs" variant="success">stage items ready</Badge>
              {/if}
            </div>
            <ul class="space-y-2">
              {#each proposalItems as item (item.id)}
                <li class="rounded border border-[var(--ds-border)] p-2 text-sm">
                  <span class="font-medium">{item.title}</span>
                  {#if item.body}<p class="mt-1 whitespace-pre-wrap text-[var(--ds-text-subtle)]">{item.body}</p>{/if}
                </li>
              {/each}
            </ul>
            {#if (pendingProposal.questions ?? []).length}
              <div>
                <p class="text-xs font-medium text-[var(--ds-text-subtle)]">Questions</p>
                <ul class="mt-1 list-disc pl-5 text-sm">
                  {#each pendingProposal.questions as q, i (i)}
                    <li>{q}</li>
                  {/each}
                </ul>
              </div>
            {/if}

            <div class="flex flex-wrap gap-2">
              <Button size="small" onclick={() => turn('accept')} disabled={busy !== ''} loading={busy === 'accept'} dataTestid="crew-planning-accept">
                Accept
              </Button>
              {#if pendingProposal.recommendAdvance}
                <Button size="small" variant="default" onclick={() => turn('advance')} disabled={busy !== ''} loading={busy === 'advance'}>
                  Advance stage
                </Button>
              {/if}
              <Button size="small" variant="default" onclick={() => turn('back')} disabled={busy !== ''} loading={busy === 'back'} title="Step the stage pointer back one">
                Back
              </Button>
            </div>

            <div class="grid gap-3 md:grid-cols-2">
              <div class="space-y-2">
                <label class="block text-xs font-medium" for="crew-planning-revise-item">Revise an item</label>
                <NativeSelect
                  id="crew-planning-revise-item"
                  bind:value={reviseItemId}
                  options={proposalItems.map((i) => ({ value: i.id, label: i.title }))}
                  placeholder={proposalItems.length ? 'Choose an item…' : 'No proposed items'}
                />
                <Textarea rows={3} bind:value={reviseText} placeholder="New body for the item…" />
                <Button
                  size="small"
                  onclick={() => turn('revise', { itemId: reviseItemId, text: reviseText })}
                  disabled={busy !== '' || !reviseItemId || !reviseText.trim()}
                  loading={busy === 'revise'}
                >
                  Revise
                </Button>
              </div>
              <div class="space-y-2">
                <label class="block text-xs font-medium" for="crew-planning-explain">Explain / give guidance</label>
                <Textarea
                  id="crew-planning-explain"
                  rows={3}
                  bind:value={explainText}
                  placeholder="Anything the facilitator should know; the AI re-proposes…"
                />
                <Button
                  size="small"
                  onclick={() => turn('explain', { text: explainText })}
                  disabled={busy !== '' || !explainText.trim()}
                  loading={busy === 'explain'}
                >
                  Explain
                </Button>
              </div>
            </div>
          </div>
        </Card>
      {/if}

      <h3 class="mt-6 mb-2 text-sm font-semibold">Items</h3>
      {#if (current.items ?? []).length === 0}
        <p class="text-sm text-[var(--ds-text-subtle)]">No items yet — the AI proposes them once the session starts.</p>
      {/if}
      {#each STAGES as s (s.stage)}
        {@const items = (current.items ?? []).filter((i) => i.stage === s.stage)}
        {#if items.length}
          <div class="mb-3">
            <p class="mb-1 text-xs text-[var(--ds-text-subtle)]">Stage {s.stage} — {s.name}</p>
            <ul class="space-y-2">
              {#each items as item (item.id)}
                <li class="rounded border border-[var(--ds-border)] p-3" data-testid="crew-planning-item-{item.id}">
                  <div class="flex flex-wrap items-center gap-2">
                    <span class="text-sm font-medium">{item.title}</span>
                    <Badge size="xs">{item.kind}</Badge>
                    <Badge size="xs" variant={ITEM_STATUS_VARIANT[item.status] ?? 'neutral'}>{item.status}</Badge>
                    <Button
                      size="small"
                      variant="default"
                      onclick={() => turn('back', { itemId: item.id })}
                      disabled={busy !== ''}
                      title="Revert this item to proposed"
                    >
                      Back
                    </Button>
                  </div>
                  {#if item.body}
                    <p class="mt-1 whitespace-pre-wrap text-sm text-[var(--ds-text-subtle)]">{item.body}</p>
                  {/if}
                </li>
              {/each}
            </ul>
          </div>
        {/if}
      {/each}

      <h3 class="mt-6 mb-2 text-sm font-semibold">Attachments</h3>
      {#if (current.attachments ?? []).length === 0}
        <p class="text-sm text-[var(--ds-text-subtle)]">
          No attachments — CSS screenshots, sketches or whiteboard photos help the facilitator.
        </p>
      {:else}
        <ul class="space-y-2">
          {#each current.attachments as a (a.name)}
            <li class="flex flex-wrap items-center gap-2 rounded border border-[var(--ds-border)] p-2 text-sm">
              <a
                class="underline"
                href={crewApi.planningAttachmentUrl(current.id, a.name)}
                target="_blank"
                rel="noopener"
              >
                {a.name}
              </a>
              {#if a.caption}<span class="text-[var(--ds-text-subtle)]">{a.caption}</span>{/if}
              <span class="text-xs text-[var(--ds-text-subtle)]">{fmtSize(a.size)}</span>
              <Badge size="xs">{a.mediaType}</Badge>
            </li>
          {/each}
        </ul>
      {/if}
      <form class="mt-3 flex flex-wrap items-center gap-2" onsubmit={uploadAttachments}>
        <input
          type="file"
          multiple
          accept="image/png,image/jpeg,image/webp,image/gif"
          class="text-sm"
          data-testid="crew-planning-attachment-file"
        />
        <Input size="small" bind:value={attachmentCaption} placeholder="Caption (optional)" ariaLabel="Attachment caption" />
        <Button
          type="submit"
          size="small"
          disabled={busy !== '' || (current.attachments ?? []).length >= MAX_ATTACHMENTS}
          loading={busy === 'upload'}
        >
          Upload
        </Button>
      </form>

      <h3 class="mt-6 mb-2 text-sm font-semibold">Transcript</h3>
      {#if (current.turns ?? []).length === 0}
        <p class="text-sm text-[var(--ds-text-subtle)]">No turns yet.</p>
      {:else}
        <ul class="space-y-2">
          {#each current.turns as t (t.id)}
            <li class="rounded border border-[var(--ds-border)] p-3 text-sm">
              <div class="flex flex-wrap items-center gap-2 text-xs">
                <Badge size="xs" variant={t.actor === 'ai' ? 'info' : 'neutral'}>{t.actor}</Badge>
                <Badge size="xs">{t.op}</Badge>
                {#if t.itemId}<code class="text-xs">{t.itemId}</code>{/if}
                <span class="text-[var(--ds-text-subtle)]">{fmtTime(t.createdAt)}</span>
              </div>
              {#if t.text}
                <p class="mt-1 whitespace-pre-wrap">{t.text}</p>
              {/if}
            </li>
          {/each}
        </ul>
      {/if}

      <div class="mt-6 flex flex-wrap items-center gap-3">
        <Button
          onclick={finalize}
          disabled={busy !== '' || current.status !== 'complete'}
          loading={busy === 'finalize'}
          dataTestid="crew-planning-finalize"
        >
          {current.status === 'finalized' ? 'Finalized' : 'Finalize'}
        </Button>
        <p class="text-sm text-[var(--ds-text-subtle)]">
          {#if current.status === 'finalized'}
            Artifacts rendered; the session is closed.
          {:else if current.status !== 'complete'}
            Finalize unlocks when all five stages are complete — currently stage {current.stage}
            ({current.stageName}).
          {:else}
            Renders the verified <code>.feature</code> contract and the architecture &amp; build plan from the accepted items.
          {/if}
        </p>
      </div>
      {#if (current.artifacts ?? []).length}
        <h3 class="mt-4 mb-2 text-sm font-semibold">Artifacts</h3>
        <ul class="space-y-2">
          {#each current.artifacts as art (art.name)}
            <li class="flex flex-wrap items-center gap-2 rounded border border-[var(--ds-border)] p-2 text-sm">
              <a class="underline" href={crewApi.planningArtifactUrl(current.id, art.name)} download data-testid="crew-planning-artifact-{art.name}">
                {art.name}
              </a>
              <Badge size="xs">{art.mediaType}</Badge>
            </li>
          {/each}
        </ul>
      {/if}
    </section>
  {:else}
    <section aria-label="Planning sessions">
      <div class="mb-3 flex items-center justify-between">
        <div>
          <h2 class="text-base font-semibold">Planning sessions</h2>
          <p class="text-sm text-[var(--ds-text-subtle)]">
            Discovery loop: a rough idea becomes a verified Gherkin contract and an architecture/build plan.
          </p>
        </div>
        <Button size="small" onclick={() => (showCreate = !showCreate)} dataTestid="crew-planning-new">
          {showCreate ? 'Cancel' : 'New session'}
        </Button>
      </div>

      {#if showCreate}
        <Card class="mb-4">
          <form
            class="space-y-3 p-4"
            onsubmit={(e) => {
              e.preventDefault();
              if (newTitle.trim()) createSession();
            }}
          >
            <div>
              <label class="mb-1 block text-sm font-medium" for="crew-planning-title">Title</label>
              <Input id="crew-planning-title" bind:value={newTitle} required maxlength={200} placeholder="What are we planning?" />
            </div>
            <div>
              <label class="mb-1 block text-sm font-medium" for="crew-planning-detail">Detail level</label>
              <NativeSelect id="crew-planning-detail" bind:value={newDetail} options={DETAILS} />
            </div>
            <div>
              <label class="mb-1 block text-sm font-medium" for="crew-planning-problem">Problem statement</label>
              <Textarea
                id="crew-planning-problem"
                rows={4}
                bind:value={newProblem}
                placeholder="Who uses it, what job it does, what success looks like…"
              />
            </div>
            <div>
              <label class="mb-1 block text-sm font-medium" for="crew-planning-files">Attachments (images, ≤ 10 MiB each)</label>
              <input
                id="crew-planning-files"
                type="file"
                multiple
                accept="image/png,image/jpeg,image/webp,image/gif"
                class="text-sm"
                onchange={(e) => (newFiles = [...e.currentTarget.files])}
              />
              {#if newFiles.length}
                <p class="mt-1 text-xs text-[var(--ds-text-subtle)]">{newFiles.length} file(s) selected</p>
              {/if}
            </div>
            <Button type="submit" disabled={busy !== ''} loading={busy === 'create'}>Create session</Button>
          </form>
        </Card>
      {/if}

      {#if loading}
        <p class="text-sm text-[var(--ds-text-subtle)]" aria-live="polite">Loading…</p>
      {:else if sessions.length === 0}
        <EmptyState
          title="No planning sessions"
          description="Create a session to run the planning loop against the AWP engine."
        />
      {:else}
        <Card padding="none">
          <table class="w-full text-sm" data-testid="crew-planning-sessions">
            <thead>
              <tr class="border-b border-[var(--ds-border)] text-left text-[var(--ds-text-subtle)]">
                <th class="px-4 py-2 font-medium">Session</th>
                <th class="px-4 py-2 font-medium">Detail</th>
                <th class="px-4 py-2 font-medium">Stage</th>
                <th class="px-4 py-2 font-medium">Status</th>
                <th class="px-4 py-2 font-medium">Updated</th>
                <th class="px-4 py-2" />
              </tr>
            </thead>
            <tbody>
              {#each sessions as s (s.id)}
                <tr class="border-b border-[var(--ds-border)] last:border-b-0">
                  <td class="px-4 py-2 font-medium">{s.title}</td>
                  <td class="px-4 py-2"><Badge size="xs">{s.detail}</Badge></td>
                  <td class="px-4 py-2">{s.stage} / 5</td>
                  <td class="px-4 py-2">
                    <Badge size="xs" variant={STATUS_VARIANT[s.status] ?? 'neutral'}>{s.status}</Badge>
                  </td>
                  <td class="px-4 py-2 text-[var(--ds-text-subtle)]">{fmtTime(s.updatedAt)}</td>
                  <td class="px-4 py-2 text-right">
                    <Button size="small" variant="default" onclick={() => open(s.id)}>Open</Button>
                  </td>
                </tr>
              {/each}
            </tbody>
          </table>
        </Card>
      {/if}
    </section>
  {/if}
</div>