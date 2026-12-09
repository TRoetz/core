<script>
  // Edits a crew member's Console harness layer (.crew/members.json). Blank
  // fields inherit from crew.yaml; governance still caps every value.
  import AlertBox from '../lib/components/AlertBox.svelte';
  import Badge from '../lib/components/Badge.svelte';
  import Checkbox from '../lib/components/Checkbox.svelte';
  import Input from '../lib/components/Input.svelte';
  import NativeSelect from '../lib/components/NativeSelect.svelte';
  import Textarea from '../lib/components/Textarea.svelte';
  import FormModal from '../lib/dialogs/FormModal.svelte';
  import { crewApi, formToOverride, overrideToForm } from './api.js';

  let { isOpen = false, member = null, harness = null, skills = [], onSaved = () => {}, onCancel = () => {} } = $props();

  const thinkingLevels = ['off', 'minimal', 'low', 'medium', 'high', 'xhigh', 'max', 'auto'];
  let form = $state(overrideToForm(null));
  let saving = $state(false);
  let error = $state('');

  $effect(() => {
    if (isOpen && member) {
      form = overrideToForm(member.override);
      error = '';
    }
  });

  const eff = $derived(member?.harness ?? {});
  const inherit = (current) => ({ value: '', label: `Inherit${current ? ` (${current})` : ''}` });
  const opts = (values, current) => [inherit(current), ...values.map((v) => ({ value: v, label: v }))];

  function toggleSkill(name, on) {
    form.skills = on ? [...form.skills, name] : form.skills.filter((s) => s !== name);
  }

  async function save() {
    error = '';
    let override;
    try {
      override = formToOverride(form);
    } catch (e) {
      error = e.message;
      return;
    }
    saving = true;
    try {
      onSaved(await crewApi.configureMember(member.role, override));
    } catch (e) {
      error = e.message;
    } finally {
      saving = false;
    }
  }

  async function reset() {
    saving = true;
    error = '';
    try {
      onSaved(await crewApi.resetMember(member.role));
    } catch (e) {
      error = e.message;
    } finally {
      saving = false;
    }
  }
</script>

{#snippet field(id, label, hint)}
  <label class="mb-1 block text-sm font-medium" for={id}>{label}</label>
  {#if hint}<p class="mb-1 text-xs text-[var(--ds-text-subtle)]">{hint}</p>{/if}
{/snippet}

<FormModal
  {isOpen}
  title="Configure {member?.name ?? ''}"
  subtitle="Harness, approvals and skills for this member's terminal. Blank fields inherit from crew.yaml."
  maxWidth="max-w-3xl"
  saveLabel="Save"
  {saving}
  onSave={save}
  {onCancel}
>
  {#if member}
    <div class="flex flex-col gap-4" data-testid="crew-member-config">
      <div class="flex flex-wrap items-center gap-1 text-xs">
        <Badge size="xs">repo: {member.repo_access}</Badge>
        <Badge size="xs">effective: {eff.adapter} · {eff.mode} · {eff.approval_mode}</Badge>
        {#if member.overridden}
          <Badge size="xs" variant="info">Console override</Badge>
          <button type="button" class="text-xs underline" onclick={reset} disabled={saving}>Reset to crew.yaml</button>
        {/if}
      </div>
      {#if member.problem}<AlertBox type="warning" message={member.problem} />{/if}

      <fieldset class="grid gap-3 md:grid-cols-3">
        <legend class="mb-2 text-sm font-semibold">Harness adaptor</legend>
        <div>
          {@render field('crew-h-adapter', 'Adaptor')}
          <NativeSelect
            id="crew-h-adapter"
            bind:value={form.adapter}
            options={[inherit(eff.adapter), ...(harness?.adapters ?? []).map((a) => ({ value: a.name, label: `${a.name} — ${a.description}` }))]}
          />
        </div>
        <div>
          {@render field('crew-h-mode', 'Mode')}
          <NativeSelect id="crew-h-mode" bind:value={form.mode} options={opts(['rpc', 'rpc-ui'], eff.mode)} />
        </div>
        <div>
          {@render field('crew-h-model', 'Model')}
          <Input id="crew-h-model" bind:value={form.model} placeholder={eff.model || 'harness default'} />
        </div>
        <div>
          {@render field('crew-h-thinking', 'Thinking')}
          <NativeSelect id="crew-h-thinking" bind:value={form.thinking} options={opts(thinkingLevels, eff.thinking)} />
        </div>
        <div>
          {@render field('crew-h-cost', 'Max cost (USD)')}
          <Input id="crew-h-cost" type="number" min={0} step={0.5} bind:value={form.max_cost_usd} placeholder={eff.max_cost_usd ? String(eff.max_cost_usd) : 'no cap'} />
        </div>
        <div>
          {@render field('crew-h-time', 'Max time')}
          <Input id="crew-h-time" bind:value={form.max_time} placeholder={eff.max_time || 'e.g. 30m'} />
        </div>
        <div>
          {@render field('crew-h-persist', 'Keep sessions')}
          <NativeSelect
            id="crew-h-persist"
            bind:value={form.persist_session}
            options={[inherit(eff.persist_session == null ? '' : eff.persist_session ? 'yes' : 'no'), { value: 'true', label: 'yes (resumable)' }, { value: 'false', label: 'no' }]}
          />
        </div>
        <div class="md:col-span-2">
          {@render field('crew-h-tools', 'Built-in tools', 'Comma separated; blank uses the harness default set.')}
          <Input id="crew-h-tools" bind:value={form.tools} placeholder={(eff.tools ?? []).join(', ') || 'all'} />
        </div>
      </fieldset>

      <fieldset class="grid gap-3 md:grid-cols-2">
        <legend class="mb-2 text-sm font-semibold">Governed answers</legend>
        <div>
          {@render field('crew-h-approval', 'Approval mode', 'When the agent must ask before running a tool.')}
          <NativeSelect id="crew-h-approval" bind:value={form.approval_mode} options={opts(harness?.approval_modes ?? [], eff.approval_mode)} />
        </div>
        <div>
          {@render field('crew-h-unattended', 'While nobody watches', 'Questions wait for a human, or are denied.')}
          <NativeSelect id="crew-h-unattended" bind:value={form.unattended} options={opts(['wait', 'deny'], eff.unattended)} />
        </div>
        <div>
          {@render field('crew-h-mcp', 'Other MCP servers', 'isolate: Windshift only through Crew. inherit: also the user and project MCP servers (needs governance).')}
          <NativeSelect id="crew-h-mcp" bind:value={form.mcp} options={opts(['isolate', 'inherit'], eff.mcp || 'isolate')} />
        </div>
        <div>
          {@render field('crew-h-ta', 'Tool approvals', 'One per line: tool=allow|prompt|deny')}
          <Textarea id="crew-h-ta" rows={4} bind:value={form.tool_approvals} placeholder="bash=prompt&#10;web_search=allow" />
        </div>
        <div>
          {@render field('crew-h-bash', 'Bash rules', 'One per line, first match wins: pattern => allow|prompt|deny')}
          <Textarea id="crew-h-bash" rows={4} bind:value={form.bash_rules} placeholder="go test * => allow&#10;git push* => deny" />
        </div>
        <div class="md:col-span-2">
          {@render field('crew-h-folders', 'Restricted folders', 'One path per line; the agent may not touch them.')}
          <Textarea id="crew-h-folders" rows={2} bind:value={form.restricted_folders} />
        </div>
      </fieldset>

      <fieldset>
        <legend class="mb-2 text-sm font-semibold">Skills</legend>
        <Checkbox
          id="crew-h-custom-skills"
          bind:checked={form.custom_skills}
          label="Choose skills for this member"
          hint={form.custom_skills ? '' : `Inherited: ${member.skills.join(', ') || 'none'}`}
          onchange={(on) => {
            if (on && !form.skills.length) form.skills = [...member.skills];
          }}
        />
        {#if form.custom_skills}
          <ul class="mt-2 grid gap-2 md:grid-cols-2" data-testid="crew-skill-list">
            {#each skills.filter((s) => !s.hidden) as s (s.name)}
              <li class="rounded border border-[var(--ds-border)] p-2">
                <Checkbox
                  id="crew-skill-{s.name}"
                  checked={form.skills.includes(s.name)}
                  onchange={(on) => toggleSkill(s.name, on)}
                  label={s.name}
                  hint={s.description}
                  size="small"
                />
                {#if s.source !== 'builtin'}<Badge size="xs">team</Badge>{/if}
              </li>
            {/each}
          </ul>
        {/if}
      </fieldset>

      {#if error}<AlertBox type="error" message={error} />{/if}
    </div>
  {/if}
</FormModal>
