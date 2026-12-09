<script>
  // Picks the Windshift workspace the crew works on, creates new workspaces and
  // assigns the crew to them. A workspace with the crew assigned is a crew project.
  import ExternalLink from '@lucide/svelte/icons/external-link';
  import FolderPlus from '@lucide/svelte/icons/folder-plus';
  import RefreshCw from '@lucide/svelte/icons/refresh-cw';
  import UserPlus from '@lucide/svelte/icons/user-plus';
  import Badge from '../lib/components/Badge.svelte';
  import Button from '../lib/components/Button.svelte';
  import Input from '../lib/components/Input.svelte';
  import NativeSelect from '../lib/components/NativeSelect.svelte';
  import Textarea from '../lib/components/Textarea.svelte';
  import FormModal from '../lib/dialogs/FormModal.svelte';
  import { crewApi, suggestWorkspaceKey, validWorkspaceKey } from './api.js';

  let { choices = [], value = $bindable(''), onChange = () => {}, onRefresh = () => {} } = $props();

  let showCreate = $state(false);
  let saving = $state(false);
  let assigning = $state(false);
  let formError = $state('');
  let error = $state('');
  let name = $state('');
  let key = $state('');
  let keyEdited = $state(false);
  let description = $state('');

  const current = $derived(choices.find((c) => String(c.id) === String(value)));
  const crewOptions = $derived(choices.filter((c) => c.crew));
  const otherOptions = $derived(choices.filter((c) => !c.crew));
  const options = $derived([
    ...crewOptions.map((c) => ({ value: String(c.id), label: `★ ${c.name} (${c.key})` })),
    ...otherOptions.map((c) => ({ value: String(c.id), label: `${c.name} (${c.key})` })),
  ]);
  const keyValid = $derived(validWorkspaceKey(key));

  function openCreate() {
    name = '';
    key = '';
    keyEdited = false;
    description = '';
    formError = '';
    showCreate = true;
  }

  function onNameInput() {
    if (!keyEdited) key = suggestWorkspaceKey(name);
  }

  async function create() {
    saving = true;
    formError = '';
    try {
      const choice = await crewApi.createWorkspace({ name: name.trim(), key, description: description.trim() });
      showCreate = false;
      await onRefresh();
      value = String(choice.id);
      onChange(value);
    } catch (e) {
      formError = e.message;
    } finally {
      saving = false;
    }
  }

  async function assign() {
    assigning = true;
    error = '';
    try {
      await crewApi.assign(Number(value));
      await onRefresh();
    } catch (e) {
      error = e.message;
    } finally {
      assigning = false;
    }
  }
</script>

<div class="flex flex-wrap items-center gap-2" data-testid="crew-workspace-picker">
  <label class="text-sm font-medium" for="crew-workspace">Workspace</label>
  <div class="w-72 max-w-full">
    <NativeSelect
      id="crew-workspace"
      size="small"
      bind:value
      onchange={() => onChange(value)}
      placeholder={choices.length ? 'Select a workspace' : 'No workspaces'}
      {options}
    />
  </div>
  {#if current}
    {#if current.crew}
      <Badge size="xs" variant="success">Crew project{current.project ? ` · ${current.project}` : ''}</Badge>
    {:else}
      <Button size="small" variant="primary" icon={UserPlus} loading={assigning} onclick={assign} dataTestid="crew-assign">
        Assign crew
      </Button>
    {/if}
    {#if current.links?.workspace}
      <Button size="small" variant="ghost" icon={ExternalLink} href={current.links.workspace} target="_blank" title="Open in Windshift">
        Open
      </Button>
    {/if}
  {/if}
  <Button size="small" variant="ghost" icon={RefreshCw} onclick={onRefresh}>Refresh</Button>
  <div class="ml-auto">
    <Button size="small" variant="default" icon={FolderPlus} onclick={openCreate} dataTestid="crew-new-workspace">
      New workspace
    </Button>
  </div>
</div>
{#if error}
  <p class="mt-1 text-xs text-[var(--ds-text-danger)]">{error}</p>
{/if}

<FormModal
  isOpen={showCreate}
  title="New workspace"
  subtitle="Creates the workspace in Windshift and assigns the crew to it."
  saveLabel="Create workspace"
  {saving}
  saveDisabled={!name.trim() || !keyValid}
  onSave={create}
  onCancel={() => (showCreate = false)}
>
  <div class="flex flex-col gap-3">
    <div>
      <label class="mb-1 block text-sm font-medium" for="crew-ws-name">Name</label>
      <Input id="crew-ws-name" bind:value={name} oninput={onNameInput} required maxlength={100} />
    </div>
    <div>
      <label class="mb-1 block text-sm font-medium" for="crew-ws-key">Key</label>
      <Input
        id="crew-ws-key"
        bind:value={key}
        oninput={() => {
          keyEdited = true;
          key = key.toUpperCase();
        }}
        maxlength={10}
      />
      <p class="mt-1 text-xs text-[var(--ds-text-subtle)]">
        2–10 upper-case letters or digits, starting with a letter. Item keys look like {key || 'KEY'}-1.
      </p>
    </div>
    <div>
      <label class="mb-1 block text-sm font-medium" for="crew-ws-desc">Description</label>
      <Textarea id="crew-ws-desc" rows={3} bind:value={description} />
    </div>
    {#if formError}
      <p class="text-sm text-[var(--ds-text-danger)]">{formError}</p>
    {/if}
  </div>
</FormModal>
