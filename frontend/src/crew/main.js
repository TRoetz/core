import { mount } from 'svelte';
import { i18n } from '../lib/stores/i18n.svelte.js';
import './crew.css';
import CrewApp from './CrewApp.svelte';

const prefersDark = window.matchMedia('(prefers-color-scheme: dark)').matches;
document.documentElement.dataset.colorMode = prefersDark ? 'dark' : 'light';

// Shared lib dialogs (FormModal, DialogFooter) label their buttons through Windshift's i18n.
i18n.init();

const app = mount(CrewApp, { target: document.getElementById('app') });

export default app;
