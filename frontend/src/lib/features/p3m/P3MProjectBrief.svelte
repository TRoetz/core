<script>
	import { t } from '../../stores/i18n.svelte.js';
	import { p3m as p3mApi } from '../../api/p3m.js';
	import { pages as pagesApi } from '../../api/pages.js';
	import WorkspacePicker from '../../pickers/WorkspacePicker.svelte';
	import PagePicker from '../../pickers/PagePicker.svelte';
	import LinkComponent from '../../components/Link.svelte';

	let { project } = $props();

	let brief = $state(null);
	let loading = $state(true);
	let error = $state('');
	// Pages are workspace-scoped: every create/link action needs a chosen workspace.
	let selectedWorkspaceId = $state(null);
	// Section key with an inline action open, and which action ('new' | 'link').
	let activeRow = $state(null);
	let activeMode = $state(null);
	let newPageTitle = $state('');
	let linkPageId = $state(null);
	let saving = $state(false);

	const load = async (id) => {
		loading = true;
		error = '';
		try {
			brief = await p3mApi.getProjectBrief(id);
		} catch {
			error = 'Failed to load delivery brief';
		} finally {
			loading = false;
		}
	};

	$effect(() => {
		const id = project?.id;
		if (id) void load(id);
	});

	// Groups in first-appearance order; standalone sections (group "") come last.
	const groupedSections = $derived.by(() => {
		const sections = brief?.sections ?? [];
		const groups = [];
		const index = new Map();
		for (const s of sections) {
			if (s.group === '') continue;
			if (!index.has(s.group)) {
				index.set(s.group, groups.length);
				groups.push({ group: s.group, rows: [] });
			}
			groups[index.get(s.group)].rows.push(s);
		}
		const standalone = sections.filter((s) => s.group === '');
		return { groups, standalone };
	});

	const openNewPage = (section) => {
		activeRow = section.section_key;
		activeMode = 'new';
		newPageTitle = (brief?.template?.title_format ?? '')
			.replaceAll('{project}', project?.title ?? '')
			.replaceAll('{section}', section.label);
	};

	const openLinkPage = (section) => {
		activeRow = section.section_key;
		activeMode = 'link';
		linkPageId = null;
	};

	const closeAction = () => {
		activeRow = null;
		activeMode = null;
	};

	const createNewPage = async (section) => {
		if (!selectedWorkspaceId) return;
		saving = true;
		error = '';
		try {
			const title = newPageTitle.trim();
			if (!title) throw new Error('Page title required');
			const content = (brief?.template?.body_template ?? '')
				.replaceAll('{project}', project?.title ?? '')
				.replaceAll('{section}', section.label)
				.replaceAll('{guidance}', brief?.template?.guidance?.[section.section_key] ?? '');
			const page = await pagesApi.createPage(selectedWorkspaceId, { title, content });
			await p3mApi.setProjectBriefSection(project.id, section.section_key, page.id);
			closeAction();
			await load(project.id);
		} catch (e) {
			error = e?.message || 'Failed to create page';
		} finally {
			saving = false;
		}
	};

	const confirmLink = async (section) => {
		if (linkPageId == null) return;
		saving = true;
		error = '';
		try {
			await p3mApi.setProjectBriefSection(project.id, section.section_key, linkPageId);
			closeAction();
			await load(project.id);
		} catch (e) {
			error = e?.message || 'Failed to link page';
		} finally {
			saving = false;
		}
	};

	const unlink = async (section) => {
		saving = true;
		error = '';
		try {
			await p3mApi.setProjectBriefSection(project.id, section.section_key, null);
			await load(project.id);
		} catch (e) {
			error = e?.message || 'Failed to unlink page';
		} finally {
			saving = false;
		}
	};
</script>

<section class="rounded-lg border border-[var(--color-ds-border,#e5e7eb)] p-4">
	<h3 class="mb-2 text-sm font-semibold">{t('p3m.briefTitle')}</h3>

	{#if loading}
		<p class="text-xs text-[var(--color-ds-text-muted,#6b7280)]">Loading…</p>
	{:else if !brief}
		{#if error}
			<p class="text-xs" style="color:#ef4444">{error}</p>
		{/if}
	{:else}
		<div class="mb-2 flex flex-col gap-1 sm:flex-row sm:items-center sm:gap-3">
			<div class="w-full sm:w-72">
				<WorkspacePicker
					multiple={false}
					allowClear
					label={t('p3m.briefWorkspace')}
					bind:value={selectedWorkspaceId}
				/>
			</div>
			{#if selectedWorkspaceId == null}
				<p class="text-xs text-[var(--color-ds-text-muted,#6b7280)]">{t('p3m.briefSelectWorkspaceHint')}</p>
			{/if}
		</div>

		{#if error}
			<p class="mb-2 text-xs" style="color:#ef4444">{error}</p>
		{/if}

		{#snippet sectionRow(s)}
			<li class="flex flex-col gap-1 px-3 py-2 text-sm sm:flex-row sm:items-center sm:justify-between">
				<span class="font-medium">{s.label}</span>
				{#if s.page_id != null}
					<div class="flex items-center gap-2">
						<LinkComponent
							href={`/workspaces/${s.page_workspace_id}/pages/${s.page_id}`}
							class="min-w-0 text-sm hover:text-ds-text-link truncate"
							style="color: var(--ds-text);"
						>
							{s.page_title}
						</LinkComponent>
						<button
							type="button"
							onclick={() => unlink(s)}
							disabled={saving}
							class="shrink-0 rounded border border-[var(--color-ds-border,#e5e7eb)] px-2 py-0.5 text-xs disabled:opacity-50"
						>
							{t('p3m.briefUnlink')}
						</button>
					</div>
				{:else if activeRow === s.section_key && activeMode === 'new'}
					<div class="flex flex-col gap-1 sm:flex-row sm:items-center">
						<input
							type="text"
							bind:value={newPageTitle}
							aria-label={t('p3m.briefPageTitle')}
							class="w-full rounded border border-[var(--color-ds-border,#e5e7eb)] px-2 py-1 text-sm sm:w-72"
						/>
						<button
							type="button"
							onclick={() => createNewPage(s)}
							disabled={saving || !newPageTitle.trim()}
							class="shrink-0 rounded bg-[var(--color-ds-primary,#2563eb)] px-2 py-0.5 text-xs font-medium text-white disabled:opacity-50"
						>
							{saving ? 'Saving…' : t('p3m.briefCreate')}
						</button>
						<button
							type="button"
							onclick={closeAction}
							class="shrink-0 rounded border border-[var(--color-ds-border,#e5e7eb)] px-2 py-0.5 text-xs"
						>
							Cancel
						</button>
					</div>
				{:else if activeRow === s.section_key && activeMode === 'link'}
					<div class="flex flex-col gap-1 sm:flex-row sm:items-center">
						<div class="w-full sm:w-72">
							<PagePicker
								workspaceId={selectedWorkspaceId}
								allowClear
								bind:value={linkPageId}
							/>
						</div>
						<button
							type="button"
							onclick={() => confirmLink(s)}
							disabled={saving || linkPageId == null}
							class="shrink-0 rounded bg-[var(--color-ds-primary,#2563eb)] px-2 py-0.5 text-xs font-medium text-white disabled:opacity-50"
						>
							{saving ? 'Saving…' : t('p3m.briefLinkPage')}
						</button>
						<button
							type="button"
							onclick={closeAction}
							class="shrink-0 rounded border border-[var(--color-ds-border,#e5e7eb)] px-2 py-0.5 text-xs"
						>
							Cancel
						</button>
					</div>
				{:else}
					<div class="flex items-center gap-2">
						<span class="text-xs text-[var(--color-ds-text-muted,#6b7280)]">{t('p3m.briefNoPage')}</span>
						<button
							type="button"
							onclick={() => openNewPage(s)}
							disabled={selectedWorkspaceId == null}
							class="shrink-0 rounded border border-[var(--color-ds-border,#e5e7eb)] px-2 py-0.5 text-xs disabled:opacity-50"
						>
							{t('p3m.briefNewPage')}
						</button>
						<button
							type="button"
							onclick={() => openLinkPage(s)}
							disabled={selectedWorkspaceId == null}
							class="shrink-0 rounded border border-[var(--color-ds-border,#e5e7eb)] px-2 py-0.5 text-xs disabled:opacity-50"
						>
							{t('p3m.briefLinkPage')}
						</button>
					</div>
				{/if}
			</li>
		{/snippet}

		{#each groupedSections.groups as g (g.group)}
			<h4 class="mb-1 mt-3 text-xs font-semibold uppercase tracking-wide text-[var(--color-ds-text-muted,#6b7280)]">{g.group}</h4>
			<ul class="divide-y divide-[var(--color-ds-border,#e5e7eb)] rounded-md border border-[var(--color-ds-border,#e5e7eb)]">
				{#each g.rows as s (s.section_key)}
					{@render sectionRow(s)}
				{/each}
			</ul>
		{/each}
		{#if groupedSections.standalone.length}
			<ul class="mt-3 divide-y divide-[var(--color-ds-border,#e5e7eb)] rounded-md border border-[var(--color-ds-border,#e5e7eb)]">
				{#each groupedSections.standalone as s (s.section_key)}
					{@render sectionRow(s)}
				{/each}
			</ul>
		{/if}
	{/if}
</section>
