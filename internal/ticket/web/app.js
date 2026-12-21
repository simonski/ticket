import { activityPanel } from './activity.js';

const api = '/rest/api/3', agile = '/rest/agile/1.0';
const byID = id => document.getElementById(id);
const main = byID('main'), dialog = byID('dialog'), modal = byID('modal'), nav = byID('nav');
const state = { project: null, projects: [], view: '', person: null, sprint: '', dashboard: '', jql: '', advancedSearch: false, text: '', status: '', assignee: '', offset: 0, generation: 0 };
const stages = ['To Do', 'In Progress', 'Done'];
const reportingStages = [['todo', 'To do'], ['doing', 'In progress'], ['blocked', 'Blocked'], ['done', 'Done'], ['rejected', 'Rejected']];
const destinations = [['home','Home'], ['issues','Issues'], ['kanban','Kanban'], ['scrum','Scrum'], ['dashboards','Dashboards'], ['tokens','API tokens'], ['admin','Settings']];
const overviewSettings = { mode: 'activity', range: '1m', chartHidden: false, sort: 'activity', archived: false };
const projectDocuments = [['README.MD','README'], ['SPECIFICATION.MD','Spec'], ['CONTRIBUTORS.MD','Contributors'], ['SDLC.MD','SDLC'], ['SECURITY.MD','Security']];
let noticeTimer;

function el(tag, text = '', attributes = {}) {
  const element = document.createElement(tag);
  if (text !== '') element.textContent = text;
  for (const [key, value] of Object.entries(attributes)) element.setAttribute(key, value);
  return element;
}
function group(className, ...children) {
  const node = el('div', '', { class: className });
  node.append(...children.filter(Boolean));
  return node;
}
function notice(message) {
  const node = byID('message');
  node.textContent = message;
  node.hidden = false;
  clearTimeout(noticeTimer);
  noticeTimer = setTimeout(() => { node.hidden = true; }, 5000);
}
function action(text, fn, primary = false) {
  const button = el('button', text, { type: 'button', class: primary ? 'primary' : '' });
  button.onclick = async () => {
    button.disabled = true;
    try { await fn(); } catch (err) { notice(err.message); } finally { button.disabled = false; }
  };
  return button;
}
function linkButton(text, fn) {
  const button = action(text, fn);
  button.classList.add('link');
  return button;
}
function select(options, value = '') {
  const node = el('select');
  for (const [id, label] of options) node.append(el('option', label, { value: id }));
  node.value = String(value);
  return node;
}
function label(text, control) {
  const node = el('label', text);
  node.append(control);
  return node;
}
function input(value = '', attrs = {}) {
  const node = el('input', '', attrs);
  node.value = value;
  return node;
}
function textarea(value = '') {
  const node = el('textarea');
  node.value = value;
  return node;
}
function form(controls, submitName, save) {
  const node = el('form', '', { class: 'stack' });
  const submit = el('button', submitName, { type: 'submit', class: 'primary' });
  node.append(...controls, group('actions', submit));
  node.onsubmit = async event => {
    event.preventDefault();
    submit.disabled = true;
    try { await save(); } catch (err) { notice(err.message); } finally { submit.disabled = false; }
  };
  return node;
}
function title(name, ...actions) { return group('page-title', el('h1', name), group('actions', ...actions)); }
function block(text) { return el('p', text, { class: 'subtle' }); }
function message(text) { return group('panel', block(text)); }
function setModal(name, ...content) {
  modal.replaceChildren(group('page-title', el('h2', name), action('Close', () => dialog.close())), group('stack', ...content));
  modal.className = 'stack';
  if (!dialog.open) dialog.showModal();
}
async function request(path, method = 'GET', payload) {
  const options = { method, credentials: 'same-origin' };
  if (payload !== undefined) {
    options.headers = { 'Content-Type': 'application/json' };
    options.body = JSON.stringify(payload);
  }
  const response = await fetch(path, options);
  if (response.status === 204) return null;
  const data = await response.json();
  if (!response.ok) {
    const error = new Error(data.errorMessages?.[0] || `Request failed (${response.status})`);
    error.status = response.status;
    throw error;
  }
  return data;
}
function query(path, args) { return path + '?' + new URLSearchParams(args); }
function textDoc(node) {
  if (typeof node === 'string') return node;
  if (!node) return '';
  if (node.type === 'text') return typeof node.text === 'string' ? node.text : '';
  if (!Array.isArray(node.content)) return '';
  return node.content.map(textDoc).join(node.type === 'doc' ? '\n' : '');
}
function shortDate(value) { return value ? new Date(value).toLocaleDateString() : ''; }
function chip(status) { return el('span', status.name, { class: 'chip', 'data-status': status.id }); }
function encode(value) { return encodeURIComponent(value); }
function projectJQL() { return state.project ? `project = ${state.project.key}` : ''; }
function writable(project = state.project) { return ['admin', 'member'].includes(project?.role); }

function renderAccount(person) {
  const account = byID('account');
  account.replaceChildren();
  if (person.registration === 'anonymous') return;

  const name = person.displayName || person.emailAddress || 'Account';
  const initials = name.trim().split(/\s+/).slice(0, 2).map(word => Array.from(word)[0]).join('').toUpperCase();
  const disclosure = el('details', '', { class: 'account-disclosure' });
  const avatar = el('summary', initials, { class: 'account-avatar', 'aria-label': `Account menu for ${name}` });
  const close = () => {
    disclosure.open = false;
    avatar.focus();
  };
  const choose = (text, fn) => action(text, () => {
    close();
    return fn();
  });
  const menu = group('account-popup', el('p', name, { class: 'account-name' }),
    person.registration === 'active' && choose('Settings', () => go(person.admin ? 'admin' : 'tokens')),
    choose('Profile', () => setModal('Profile', group('profile-details',
      el('p', name, { class: 'profile-name' }),
      person.emailAddress && block(person.emailAddress),
      person.admin && block('Administrator')))),
    choose('Sign out', async () => { await request('/auth/logout', 'POST'); location.href = '/'; }));
  disclosure.append(avatar, menu);
  disclosure.addEventListener('keydown', event => {
    if (event.key === 'Escape' && disclosure.open) {
      event.preventDefault();
      close();
    }
  });
  account.append(disclosure);
}

document.addEventListener('pointerdown', event => {
  const disclosure = byID('account').querySelector('details[open]');
  if (disclosure && !disclosure.contains(event.target)) disclosure.open = false;
});

async function session() {
  state.person = await request('/auth/status');
  renderAccount(state.person);
  if (state.person.registration !== 'active') {
    byID('sidebar').hidden = true;
    byID('primary-nav').hidden = true;
    const signIn = state.person.registration === 'anonymous';
    if (signIn) {
      const username = input(state.person.usernameEnabled ? '' : 'admin', { required: '', autocomplete: 'username' });
      const password = input('', { type: 'password', required: '', autocomplete: 'current-password', maxlength: 1024 });
      const local = state.person.adminConfigured || state.person.localSetup || state.person.usernameEnabled;
      const login = local && form([label('Username', username), label('Password', password)], 'Sign in', async () => {
        await request('/auth/password', 'POST', { username: username.value, password: password.value });
        password.value = '';
        await session();
      });
      const google = state.person.googleEnabled && el('a', 'Sign in with Google', {
        class: 'button', href: '/auth/google' + (location.hash === '#tokens' ? '?view=tokens' : ''),
      });
      const signup = state.person.signupEnabled && linkButton('Create an account', showUsernameSignup);
      main.replaceChildren(group('panel sign-in', el('h1', 'Sign in to Ticket'),
        state.person.localSetup && block('Use admin / password to set your administrator password.'),
        !local && block('Set the administrator password on the server to enable password sign-in.'),
        login, signup, google));
      if (login) username.focus();
      return;
    }
    if (state.person.registration === 'password-setup') {
      main.replaceChildren(group('panel sign-in', el('h1','Set your administrator password'), passwordForm('Set password')));
      return;
    }
    const descriptions = {
      pending: ['Approval pending', 'An administrator needs to approve your registration.'],
      unregistered: ['Registration closed', 'Your Google identity is verified. Registration on this instance is closed.'],
      suspended: ['Account suspended', 'Contact your Ticket administrator to restore access.'],
    };
    const [heading, description] = descriptions[state.person.registration];
    main.replaceChildren(group('panel sign-in', el('h1',heading), block(description),
      el('a','Check registration',{class:'button',href:'/'})));
    return;
  }
  await loadProjects(currentRoute().project);
  await restoreRoute();
}
function showUsernameSignup() {
  const username = input('', { required: '', autocomplete: 'username', maxlength: 64 });
  const password = input('', { required: '', type: 'password', autocomplete: 'new-password', minlength: 15, maxlength: 1024 });
  const confirm = input('', { required: '', type: 'password', autocomplete: 'new-password', minlength: 15, maxlength: 1024 });
  setModal('Create an account', form([label('Username', username), label('Password', password), label('Confirm password', confirm)], 'Register', async () => {
    if (password.value !== confirm.value) throw new Error('Passwords do not match');
    const account = await request('/auth/register', 'POST', { username: username.value, password: password.value });
    password.value = confirm.value = '';
    dialog.close();
    notice(account.registration === 'pending' ? 'Account requested. An administrator needs to approve it.' : 'Account created. You can now sign in.');
  }));
}

function passwordForm(button) {
  const current = input('', { type: 'password', required: '', autocomplete: 'current-password', maxlength: 1024 });
  const next = input('', { type: 'password', required: '', autocomplete: 'new-password', minlength: 15, maxlength: 1024 });
  const confirm = input('', { type: 'password', required: '', autocomplete: 'new-password', minlength: 15, maxlength: 1024 });
  return form([label('Current password', current), label('New password (at least 15 characters)', next),
    label('Confirm new password', confirm)], button, async () => {
    if (next.value !== confirm.value) throw new Error('Passwords do not match');
    await request('/auth/password/change','POST',{ currentPassword: current.value, newPassword: next.value });
    current.value = next.value = confirm.value = '';
    if (dialog.open) dialog.close();
    await session();
    notice('Password updated. Sign in with your new password.');
  });
}
async function allPages(path, field = 'values', params = {}) {
  const values = [];
  for (let offset = 0; ; ) {
    const page = await request(query(path, { ...params, startAt: offset, maxResults: 100 }));
    const items = page[field] || [];
    values.push(...items);
    offset += items.length;
    if (!items.length || page.isLast || offset >= page.total) return values;
  }
}
async function loadProjects(preferred) {
  setProjects(await allPages(api + '/project/search'), preferred);
}
function setProjects(projects, preferred) {
  state.projects = projects;
  state.project = state.projects.find(item => item.key === (preferred || state.project?.key)) || state.projects[0] || null;
  const dropdown = byID('project');
  dropdown.replaceChildren(...state.projects.map(item => el('option', item.key + ' · ' + item.name, { value: item.key })));
  dropdown.disabled = !state.project;
  dropdown.value = state.project?.key || '';
  dropdown.onchange = () => openProject(state.projects.find(item => item.key === dropdown.value), state.view === 'home' ? 'issues' : state.view);
}
function openProject(project, view = 'issues', status = '') {
  state.project = project;
  if (!state.projects.some(item => item.key === project.key)) setProjects([...state.projects, project], project.key);
  else byID('project').value = project.key;
  state.sprint = state.jql = state.text = state.assignee = '';
  state.status = status;
  state.advancedSearch = false;
  state.offset = 0;
  return go(view);
}
function currentRoute() {
  const [view, params] = location.hash.slice(1).split('?');
  return { view, project: new URLSearchParams(params).get('project') };
}
function restoreRoute() {
  const { view, project } = currentRoute();
  const found = state.projects.find(item => item.key === project);
  if (found && found !== state.project) {
    state.project = found;
    byID('project').value = found.key;
    state.sprint = state.jql = state.text = state.status = state.assignee = '';
    state.advancedSearch = false;
    state.offset = 0;
  }
  return go(destinations.some(([key]) => key === view) && (view !== 'admin' || state.person.admin) ? view : 'home', true);
}
window.addEventListener('popstate', () => {
  if (state.person?.registration === 'active') restoreRoute();
});
async function go(view, replace = false) {
  const leavingHome = state.view === 'home' && view !== 'home';
  state.view = view;
  const version = ++state.generation;
  const hash = '#' + view + (['issues','kanban','scrum','admin'].includes(view) && state.project
    ? '?' + new URLSearchParams({ project: state.project.key }) : '');
  if (location.hash !== hash) history[replace ? 'replaceState' : 'pushState'](null, '', hash);
  const primaryNav = byID('primary-nav');
  const previousFocus = document.activeElement?.dataset.destination;
  primaryNav.hidden = false;
  byID('sidebar').hidden = view === 'home';
  primaryNav.replaceChildren();
  nav.replaceChildren();
  for (const [key, text] of destinations) {
    if (key === 'admin') continue;
    const button = action(text, () => go(key));
    button.dataset.destination = key;
    if (key === view) button.setAttribute('aria-current', 'page');
    (['home', 'issues'].includes(key) ? primaryNav : nav).append(button);
    if (key === previousFocus) button.focus();
  }
  main.replaceChildren(block('Loading…'));
  const renderer = { home: overviewView, issues: issuesView, kanban: () => boardView('kanban'), scrum: () => boardView('scrum'), dashboards: dashboardView, tokens: tokenView, admin: adminView }[view];
  try {
    if (leavingHome) {
      const projects = await allPages(api + '/project/search');
      if (version !== state.generation) return;
      setProjects(projects);
    }
    const content = await renderer();
    if (version === state.generation) main.replaceChildren(...content);
  } catch (err) {
    if (version === state.generation) main.replaceChildren(el('p', err.message, { class: 'muted-error' }), action('Retry', () => go(view)));
  }
}
const refresh = () => go(state.view);
const activityDate = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'short' });
function overviewProject(entry, archived) {
  const { project, todo, inProgress, done, blocked, rejected, latestActivity, color, documents } = entry;
  const counts = el('dl', '', { class: 'overview-counts' });
  for (const [index, value] of [todo, inProgress, done].entries()) {
    const label = stages[index];
    const count = linkButton(String(value), () => openProject(project, 'issues', String(index + 1)));
    count.setAttribute('aria-label', `${project.name}: ${value} ${label.toLowerCase()} issues`);
    count.dataset.overviewFocus = project.key + ':' + index;
    const number = el('dd'); number.append(count);
    counts.append(group('', el('dt', label), number));
  }
  const total = todo + inProgress + done;
  const progress = total > 0 && el('meter', '', { min: 0, max: total, value: done, 'aria-label': `${done} of ${total} issues done` });
  const activity = latestActivity ? group('overview-activity',
    el('time', activityDate.format(new Date(latestActivity.updated)), { datetime: latestActivity.updated }),
    linkButton(`${latestActivity.key} · ${latestActivity.summary}`, () => issueDetail(latestActivity.key))) : block('No recorded activity');
  const card = el('li', '', { class: 'panel overview-project' });
  const heading = el('h2');
  const colorMark = el('span', '', { class: 'project-mark', 'data-color': color, 'aria-hidden': 'true' });
  const projectLink = linkButton(project.name, () => openProject(project));
  projectLink.dataset.overviewFocus = project.key;
  if (latestActivity) activity.lastChild.dataset.overviewFocus = latestActivity.key;
  heading.append(colorMark, projectLink);
  const attention = group('work-attention',
    blocked > 0 && el('span', `${blocked} blocked`, { class: 'work-blocked' }),
    rejected > 0 && el('span', `${rejected} rejected`));
  const extraDocs = documents.filter(name => !projectDocuments.some(([known]) => known === name));
  const shortcuts = [...projectDocuments, ...extraDocs.map(name => [name, name.slice(0, -3)])];
  const docs = group('project-documents', ...shortcuts.map(([name, title]) => {
    const published = documents.includes(name);
    const button = action(title, () => showProjectDocument(project, name, title, published));
    button.dataset.overviewFocus = project.key + ':' + name;
    if (!published) {
      button.classList.add('document-missing');
      button.setAttribute('aria-label', title + ' (unpublished)');
    }
    return button;
  }));
  const options = linkButton('Activity settings', () => projectActivitySettings(entry, archived));
  options.dataset.overviewFocus = project.key + ':settings';
  card.append(group('overview-name', group('work-attention', el('span', project.key, { class: 'key' }), attention), heading,
    project.description && el('p', project.description, { class: 'subtle' }), docs),
  group('overview-work', counts, progress), group('overview-activity', activity, options));
  return card;
}

function projectActivityPath(project) { return '/ticket/project/' + encode(project.key) + '/activity-settings'; }
async function projectActivitySettings(entry, archived) {
  const { project, color } = entry;
  const endpoint = projectActivityPath(project);
  const data = await request(endpoint);
  async function save(values, keepOpen = false) {
    await request(endpoint, 'PUT', values);
    if (!keepOpen) dialog.close();
    await refresh();
    if (keepOpen) await projectActivitySettings(entry, archived);
  }
  const colors = select([['', 'Default'], ['amber', 'Amber'], ['blue', 'Blue'], ['green', 'Green'], ['rose', 'Rose'], ['violet', 'Violet']], color);
  const bulk = select(reportingStages, 'done');
  const hidden = data.archivedIssues.map(issue => group('archived-issue',
    linkButton(issue.key + ' · ' + issue.summary, () => issueDetail(issue.key)),
    writable(project) && action('Restore ' + issue.key, () => save({ issue: issue.key, archived: false }, true))));
  setModal(project.name + ' activity', block('Archiving hides records from Home and its charts. They stay available in Issues and boards.'),
    project.role === 'admin' && group('stack', form([label('Project color', colors)], 'Save color', () => save({ color: colors.value })),
      action(archived ? 'Restore project' : 'Archive project', async () => {
        if (archived || confirm(`Archive ${project.name} from Home?`)) await save({ archived: !archived });
      })),
    writable(project) && form([label('Work status', bulk)], 'Archive issues by status', async () => {
      if (confirm('Archive all issues with this work status from Home?')) await save({ status: bulk.value, archived: true }, true);
    }),
    el('h3', 'Archived issues'), hidden.length ? group('stack', ...hidden) : block('No archived issues.'));
}

async function showProjectDocument(project, name, title, published) {
  const path = '/ticket/project/' + encode(project.key) + '/documents/' + encode(name);
  let data;
  if (published) {
    try { data = await request(path); }
    catch (err) { if (err.status !== 404) throw err; }
  }
  const canEdit = writable(project);
  const body = textarea(data?.body || '');
  body.required = true;
  body.rows = 12;
  const editor = form([label('Markdown', body)], 'Publish document', async () => {
    await request(path, 'PUT', { body: body.value });
    dialog.close();
    await refresh();
    notice(title + ' published');
  });
  const edit = el('details');
  edit.append(el('summary', 'Edit document'), editor);
  const content = el('article', '', { class: 'project-document' });
  // The server's Markdown renderer escapes raw HTML.
  if (data) content.innerHTML = data.html;
  setModal(project.name + ' · ' + title, data ? content : block('This document hasn’t been published.'),
    canEdit && (data ? edit : editor));
}

async function overviewView() {
  const endpoint = '/ticket/projects/overview';
  const fetchOverview = settings => request(query(endpoint, settings.archived ? { archived: true }
    : settings.chartHidden ? {} : { chart: settings.mode, range: settings.range }));
  let settings = { ...overviewSettings };
  let { values, chart } = await fetchOverview(settings);
  let previous = JSON.stringify({ chart, values });
  let requestVersion = 0;
  const sort = select([['activity', 'Recent activity'], ['health', 'Project health'], ['open', 'Most open issues'], ['name', 'Project name']], settings.sort);
  const connection = el('span', 'Reconnecting…', { class: 'overview-connection', role: 'status', hidden: '' });
  const list = el('ul', '', { class: 'overview-list', 'aria-label': settings.archived ? 'Archived projects' : 'Projects' });
  const empty = message(settings.archived ? 'No archived projects.' : 'No projects yet. Create a project or ask an administrator for access.');
  const graph = activityPanel({ el, group, action, select, label, stages }, settings, async changes => {
    const next = { ...settings, ...changes };
    if (await update(next, true)) {
      Object.assign(settings, changes);
      Object.assign(overviewSettings, changes);
      graph.render(chart, values);
    } else graph.render(chart, values);
  });
  function renderProjects() {
    const focused = list.contains(document.activeElement) && document.activeElement.dataset.overviewFocus;
    const sorted = [...values];
    const byName = (a, b) => a.project.name.localeCompare(b.project.name) || a.project.key.localeCompare(b.project.key);
    if (sort.value === 'name') sorted.sort(byName);
    if (sort.value === 'health') {
      const needsAttention = entry => entry.blocked + projectDocuments.filter(([name]) => !entry.documents.includes(name)).length;
      sorted.sort((a, b) => needsAttention(b) - needsAttention(a));
    }
    if (sort.value === 'open') sorted.sort((a, b) => (b.todo + b.inProgress) - (a.todo + a.inProgress) || byName(a, b));
    list.replaceChildren(...sorted.map(entry => overviewProject(entry, settings.archived)));
    list.hidden = sorted.length === 0;
    empty.hidden = !list.hidden;
    if (focused) {
      const selector = key => `[data-overview-focus="${CSS.escape(key)}"]`;
      (list.querySelector(selector(focused)) || list.querySelector(selector(focused.split(/[-:]/)[0])) || sort).focus({ preventScroll: true });
    }
  }
  async function update(next, interactive = false) {
    const version = ++requestVersion;
    try {
      const data = await fetchOverview(next);
      if (!list.isConnected || version !== requestVersion) return false;
      connection.hidden = true;
      const snapshot = JSON.stringify(data);
      if (snapshot !== previous) {
        const projectsChanged = JSON.stringify(data.values) !== JSON.stringify(values);
        values = data.values;
        chart = data.chart;
        previous = snapshot;
        if (projectsChanged) {
          renderProjects();
          capture.hidden = !values.some(entry => writable(entry.project));
        }
        if (!interactive) graph.render(chart, values);
      }
      return true;
    } catch (err) {
      if (!list.isConnected || version !== requestVersion) return false;
      if (err.status === 401 || err.status === 403) {
        list.replaceChildren();
        await session().catch(error => notice(error.message));
      } else {
        connection.hidden = false;
        if (interactive) notice(err.message);
      }
      return false;
    }
  }
  async function poll() {
    if (!list.isConnected) return;
    if (!document.hidden && !dialog.open && !graph.pending) await update(settings);
    window.setTimeout(poll, 5000);
  }
  sort.onchange = () => {
    settings.sort = overviewSettings.sort = sort.value;
    renderProjects();
  };
  renderProjects();
  graph.render(chart, values);
  window.setTimeout(poll, 5000);
  const capture = action('Quick add', () => quickAdd(values.map(entry => entry.project)), true);
  capture.hidden = settings.archived || !values.some(entry => writable(entry.project));
  graph.node.hidden = settings.archived;
  const archiveToggle = action(settings.archived ? 'Active projects' : 'Archived projects', () => {
    overviewSettings.archived = !settings.archived;
    return refresh();
  });
  return [title(settings.archived ? 'Archived projects' : 'Projects', connection, capture, state.person.admin && action('New project', newProject)),
    graph.node, group('overview-controls', archiveToggle, label('Sort by', sort)), list, empty];
}

function issueTable(items) {
  const table = el('table');
  const head = el('thead'), row = el('tr');
  ['Issue', 'Summary', 'Status', 'Assignee', 'Priority'].forEach(value => row.append(el('th', value)));
  head.append(row);
  const body = el('tbody');
  for (const item of items) {
    const line = el('tr');
    for (const content of [linkButton(item.key, () => issueDetail(item.key)), el('span', item.fields.summary),
      workChip(item.fields), el('span', item.fields.assignee?.displayName || 'Unassigned'), el('span', item.fields.priority?.name || '')]) {
      const cell = el('td'); cell.append(content); line.append(cell);
    }
    body.append(line);
  }
  table.append(head, body);
  return group('panel table-wrap', table);
}
function issueQuery() {
  if (state.advancedSearch) return state.jql || projectJQL();
  const conditions = [projectJQL()].filter(Boolean);
  if (state.text) {
    const value = JSON.stringify(state.text);
    conditions.push(`(key = ${value} OR text ~ ${value})`);
  }
  if (state.status) conditions.push(`status = ${state.status}`);
  if (state.assignee === 'me') conditions.push('assignee = currentUser()');
  if (state.assignee === 'empty') conditions.push('assignee IS EMPTY');
  return conditions.join(' AND ');
}
async function issuesView() {
  const top = title(state.project?.name || 'Issues', writable() && action('Create issue', newIssue, true), state.person.admin && action('New project', newProject));
  if (!state.project) return [top, message('Create a project or ask an administrator for access.')];
  const jql = input(state.jql || projectJQL(), { placeholder: 'Enter a query' });
  const text = input(state.text, { placeholder: 'Issue key, summary or description', maxlength: 500 });
  const status = select([['','Any status'], ...stages.map((value, index) => [index + 1,value])], state.status);
  const assignee = select([['','Any assignee'],['me','Assigned to me'],['empty','Unassigned']], state.assignee);
  const controls = state.advancedSearch ? [label('Query', jql)] : [
    label('Search', text), label('Status', status), label('Assignee', assignee),
  ];
  const find = form(controls, 'Search', () => {
    if (state.advancedSearch) state.jql = jql.value.trim();
    else Object.assign(state, { text: text.value.trim(), status: status.value, assignee: assignee.value });
    state.offset = 0;
    return refresh();
  });
  find.className = 'search';
  const toggle = linkButton(state.advancedSearch ? 'Simple search' : 'Advanced search', () => {
    if (!state.advancedSearch && !state.jql) {
      Object.assign(state, { text: text.value.trim(), status: status.value, assignee: assignee.value });
      state.jql = issueQuery();
    } else if (state.advancedSearch) state.jql = jql.value.trim();
    state.advancedSearch = !state.advancedSearch;
    state.offset = 0;
    return refresh();
  });
  const result = await request(query(api + '/search/jql', {
    jql: issueQuery(), fields: 'summary,status,assignee,priority,workReport', startAt: state.offset, maxResults: 30,
  }));
  const pages = [];
  if (state.offset > 0) pages.push(action('Previous', () => { state.offset = Math.max(0, state.offset - 30); return refresh(); }));
  if (!result.isLast) pages.push(action('Next', () => { state.offset += 30; return refresh(); }));
  return [top, find, toggle, result.issues.length ? issueTable(result.issues) : message('No issues match this search.'), group('actions', ...pages)];
}
function newProject() {
  const key = input('', { required: '', maxlength: 15 }), name = input('', { required: '' }), description = textarea();
  setModal('New project', form([group('grid-form', label('Key', key), label('Name', name)), label('Description', description)], 'Create project', async () => {
    const result = await request(api + '/project', 'POST', { key: key.value, name: name.value, description: description.value });
    state.jql = state.sprint = state.text = state.status = state.assignee = ''; state.offset = 0;
    await loadProjects(result.key); dialog.close(); await go('issues');
  }));
}
function newIssue() {
  const summary = input('', { required: '', maxlength: 500 }), description = textarea(), parent = input();
  const type = select(['Task','Story','Bug','Epic','Subtask'].map(value => [value, value]), 'Task');
  setModal('Create issue', form([label('Summary', summary), label('Description', description), group('grid-form', label('Issue type', type), label('Parent issue key', parent))], 'Create issue', async () => {
    const fields = { project: { key: state.project.key }, summary: summary.value, description: description.value, issuetype: { name: type.value } };
    if (parent.value.trim()) fields.parent = { key: parent.value.trim().toUpperCase() };
    const issue = await request(api + '/issue', 'POST', { fields });
    dialog.close(); notice(`${issue.key} created`); await refresh();
  }));
}
function quickAdd(available) {
  const projects = available.filter(project => writable(project));
  if (!projects.length) return;
  const preferred = projects.find(project => project.key === state.project?.key) || projects[0];
  const destination = select(projects.map(project => [project.key, project.name]), preferred.key);
  const summary = input('', { required: '', maxlength: 500, autofocus: '' });
  setModal('Quick add', form([label('Summary', summary), label('Project', destination)], 'Create issue', async () => {
    const issue = await request(api + '/issue', 'POST', {
      fields: { project: { key: destination.value }, summary: summary.value },
    });
    dialog.close();
    notice(`${issue.key} created`);
    await refresh();
  }));
}
function workChip(fields) {
  const status = fields.workReport?.status;
  if (status === 'blocked') return el('span', 'Blocked', { class: 'chip work-blocked' });
  if (status === 'rejected') return el('span', 'Rejected', { class: 'chip' });
  return chip(fields.status);
}
function workReportPanel(fields, mayEdit, save) {
  const report = fields.workReport || {};
  const status = report.status || ['todo', 'doing', 'done'][Number(fields.status.id) - 1];
  const summary = group('work-attention', workChip(fields),
    report.progress != null && el('span', `${report.progress}%`));
  const blocker = report.blocker && el('p', report.blocker, { class: 'detail-text' });
  if (!mayEdit) return group('panel stack', summary, blocker);
  const stage = select(reportingStages, status);
  const progress = input(report.progress ?? '', { type: 'number', min: '0', max: '100', step: '1' });
  const reason = textarea(report.blocker || '');
  reason.maxLength = 2000;
  const reasonField = label('Blocker', reason);
  stage.onchange = () => { reasonField.hidden = stage.value !== 'blocked'; };
  stage.onchange();
  const editor = el('details', '', { class: 'work-report-editor' });
  editor.append(el('summary', 'Report progress'), form([
    group('grid-form', label('Work status', stage), label('Progress (%)', progress)), reasonField,
  ], 'Save report', () => save({
    status: stage.value, progress: progress.value === '' ? null : Number(progress.value),
    blocker: stage.value === 'blocked' ? reason.value : '',
  })));
  return group('panel stack', summary, blocker, editor);
}
async function issueDetail(key) {
  const path = api + '/issue/' + encode(key);
  const issue = await request(path);
  const [comments, project, historyData] = await Promise.all([
    allPages(path + '/comment', 'comments'), request(api + '/project/' + issue.fields.project.id), request(path + '/changelog')
  ]);
  const mayEdit = ['member','admin'].includes(project.role), f = issue.fields;
  const summary = input(f.summary, { required: '' }), description = textarea(textDoc(f.description));
  const status = select(stages.map((name, index) => [index + 1, name]), f.status.id);
  const priority = select(['Highest','High','Medium','Low','Lowest'].map(value => [value,value]), f.priority?.name);
  const parent = input(f.parent?.key || '');
  const assignmentSearch = input('', { placeholder: 'Search users by name or email' });
  const assignment = select([['','Unassigned'], ...(f.assignee ? [[f.assignee.accountId, f.assignee.displayName]] : [])], f.assignee?.accountId || '');
  const controls = mayEdit ? form([
    label('Summary', summary), label('Description', description), group('grid-form', label('Status', status), label('Priority', priority), label('Parent', parent)),
    group('grid-form', label('Assignee', assignment), label('Find an assignee', assignmentSearch), action('Find users', async () => {
      const result = await request(query(api + '/user/search', { query: assignmentSearch.value }));
      const old = assignment.value, options = [['','Unassigned'], ...result.map(item => [item.accountId,item.displayName])];
      if (f.assignee && !result.find(item => item.accountId === f.assignee.accountId)) options.push([f.assignee.accountId,f.assignee.displayName]);
      assignment.replaceChildren(...options.map(([id,label]) => el('option',label,{value:id})));
      assignment.value = options.some(([id]) => id === old) ? old : '';
    })),
  ], 'Save changes', async () => {
    const fields = { summary: summary.value, priority: { name: priority.value } };
    if (description.value !== textDoc(f.description)) fields.description = description.value;
    if (parent.value.trim().toUpperCase() !== (f.parent?.key || '')) fields.parent = parent.value.trim() ? { key: parent.value.trim().toUpperCase() } : null;
    if (assignment.value !== (f.assignee?.accountId || '')) fields.assignee = assignment.value ? { accountId: assignment.value } : null;
    await request(path, 'PUT', { fields, transition: { id: status.value } });
    await refresh(); await issueDetail(key); notice('Issue saved');
  }) : group('stack', el('h3', f.summary), chip(f.status), el('p', textDoc(f.description), { class:'detail-text' }));
  const comment = textarea(); comment.required = true;
  const entries = comments.map(c => group('comment', el('strong', c.author?.displayName || 'Unknown'),
    el('p', textDoc(c.body), { class: 'detail-text' }), el('small', shortDate(c.created))));
  const source = f.backlogSource;
  const sourceURL = source && URL.parse(source.projectUrl);
  const sourceLabel = source && `Project ${source.projectId} · ${source.taskId}`;
  const backlog = source && group('panel stack', el('h3','Backlog source'),
    sourceURL && ['https:', 'http:'].includes(sourceURL.protocol)
      ? el('a', sourceLabel, { href: sourceURL.href })
      : el('span', sourceLabel),
    block(`Source status: ${source.status}${source.progress == null ? '' : ' · Progress: ' + source.progress + '%'}`),
    source.archived && block('Archived in Backlog'),
    source.blocker && el('p',source.blocker,{class:'detail-text'}));
  const attachments = (f.attachment || []).map(a => el('a', a.filename, { href: api + '/attachment/content/' + a.id }));
  const changes = historyData.values.map(entry => group('comment', el('strong', entry.author?.displayName || 'Unknown'),
    ...entry.items.map(item => block(`${item.field}: ${item.fromString || '—'} → ${item.toString || '—'}`)), el('small', shortDate(entry.created))));
  const history = el('details'); history.append(el('summary', 'Change history'), ...changes);
  const report = workReportPanel(f, mayEdit, async workReport => {
    await request(path, 'PUT', { fields: { workReport } });
    await refresh(); await issueDetail(key); notice('Work report saved');
  });
  const archive = mayEdit && action(f.activityArchived ? 'Restore to activity' : 'Archive from activity', async () => {
    await request(projectActivityPath(project), 'PUT', { issue: key, archived: !f.activityArchived });
    dialog.close();
    await refresh();
    notice(`${key} ${f.activityArchived ? 'restored to' : 'archived from'} activity`);
  });
  setModal(key, report, controls, backlog, group('stack comments', el('h3', 'Comments'), ...entries),
    mayEdit && form([label('Add comment', comment)], 'Post comment', async () => { await request(path + '/comment', 'POST', { body: comment.value }); await issueDetail(key); }),
    attachments.length && group('stack', el('h3', 'Attachments'), ...attachments), history, archive,
    mayEdit && action('Delete issue', async () => {
      if (!confirm(`Delete ${key}?`)) return;
      await request(path, 'DELETE'); dialog.close(); await refresh();
    }));
}
async function boardView(kind) {
  if (!state.project) return [title(kind === 'scrum' ? 'Scrum' : 'Kanban'), message('Choose a project first.')];
  const { values: boards } = await request(query(agile + '/board', { projectKeyOrId: state.project.id, type: kind, maxResults: 1 }));
  if (!boards.length) return [title(kind), message('There is no board for this project.')];
  const board = boards[0];
  const endpoint = agile + '/board/' + board.id;
  const sprints = kind === 'scrum' ? await allPages(endpoint + '/sprint') : [];
  if (kind === 'scrum' && state.sprint && !sprints.some(sprint => String(sprint.id) === state.sprint)) state.sprint = '';
  const sprint = sprints.find(value => String(value.id) === state.sprint);
  const endpointIssues = kind === 'kanban' ? endpoint + '/issue' : sprint ? agile + '/sprint/' + sprint.id + '/issue' : endpoint + '/backlog';
  const buttons = [];
  if (kind === 'scrum') {
    const selection = select([['','Backlog'], ...sprints.map(item => [item.id,`${item.name} · ${item.state}`])], state.sprint);
    selection.onchange = () => { state.sprint = selection.value; refresh(); };
    buttons.push(label('Sprint', selection));
    if (writable()) {
      buttons.push(action('New sprint', () => newSprint(board)));
      if (sprint && sprint.state !== 'closed') {
        buttons.push(action(sprint.state === 'future' ? 'Start sprint' : 'Close sprint', async () => {
          await request(agile + '/sprint/' + sprint.id, 'POST', { state: sprint.state === 'future' ? 'active' : 'closed' });
          await refresh();
        }, true));
      }
    }
  }
  if (writable()) buttons.push(action('Create issue', newIssue));
  const boardColumns = await loadBoardColumns(endpointIssues, kind, sprint, sprints);
  return [title(board.name, ...buttons), sprint?.goal && block(sprint.goal), boardColumns].filter(Boolean);
}

async function loadBoardColumns(path, kind, sprint, sprints) {
  const pageSize = 20;
  const canMove = writable() && sprint?.state !== 'closed';
  const columns = group('columns');
  const pages = stages.map((name, index) => ({
    node: group('column'), name, stage: String(index + 1), start: 0, issues: [], isLast: true,
  }));
  let updating = false;
  const load = (page, start = page.start, limit = pageSize) => request(query(path, {
    jql: `status = ${page.stage} ORDER BY rank`, fields: 'summary,status,assignee',
    startAt: start, maxResults: limit, includeTotal: 'false',
  }));
  async function reload(page, start = page.start) {
    let result = await load(page, start);
    if (start > 0 && result.issues.length === 0) {
      start = Math.max(0, start - pageSize);
      result = await load(page, start);
    }
    Object.assign(page, { start, issues: result.issues, isLast: result.isLast });
    render(page);
  }
  async function run(update) {
    if (updating) throw new Error('Wait for the current board update to finish.');
    updating = true;
    try { await update(); } finally { updating = false; }
  }
  const changeStatus = (key, from, to) => run(async () => {
    if (from === to) return;
    await request(api + '/issue/' + encode(key) + '/transitions', 'POST', { transition: { id: to.stage } });
    await Promise.all([reload(from), reload(to)]);
  });
  function render(page) {
    const node = page.node;
    const cards = page.issues.map((item, position) => {
      const card = group('card', el('span', item.key, { class:'key' }), linkButton(item.fields.summary, () => issueDetail(item.key)),
        el('small', item.fields.assignee?.displayName || 'Unassigned'));
      if (!canMove) return card;
      card.draggable = true;
      card.ondragstart = event => event.dataTransfer.setData('text/plain', item.key);
      const move = select(stages.map((value, at) => [at + 1, value]), page.stage);
      move.setAttribute('aria-label', 'Move ' + item.key + ' to status');
      move.onchange = async () => {
        try { await changeStatus(item.key, page, pages[Number(move.value) - 1]); }
        catch (err) { move.value = page.stage; notice(err.message); }
      };
      const rank = (direction) => run(async () => {
        const absolute = page.start + position + direction;
        const other = page.issues[position + direction] || (await load(page, absolute, 1)).issues[0];
        if (!other) return reload(page);
        const field = direction < 0 ? 'rankBeforeIssue' : 'rankAfterIssue';
        await request(agile + '/issue/rank', 'PUT', { issues: [item.key], [field]: other.key });
        await reload(page);
      });
      card.append(move, group('actions',
        page.start + position > 0 && action('Rank up', () => rank(-1)),
        (position + 1 < page.issues.length || !page.isLast) && action('Rank down', () => rank(1))));
      if (kind === 'scrum') {
        const current = sprint ? String(sprint.id) : '';
        const target = select([['','Backlog'], ...sprints.filter(s => s.state !== 'closed').map(s => [s.id,s.name])], current);
        target.setAttribute('aria-label', 'Move ' + item.key + ' to sprint or backlog');
        target.onchange = async () => {
          try {
            await run(async () => {
              const route = target.value ? agile + '/sprint/' + target.value + '/issue' : agile + '/backlog/issue';
              await request(route, 'POST', { issues: [item.key] });
              await reload(page);
            });
          } catch (err) { target.value = current; notice(err.message); }
        };
        card.append(target);
      }
      return card;
    });
    const range = page.issues.length ? `${page.start + 1}–${page.start + page.issues.length}` : '';
    node.replaceChildren(el('h2', range ? `${page.name} · ${range}` : page.name), ...cards,
      group('actions',
        page.start > 0 && action('Previous', () => run(() => reload(page, Math.max(0, page.start - pageSize)))),
        !page.isLast && action('Next', () => run(() => reload(page, page.start + pageSize)))));
  }
  for (const page of pages) {
    if (canMove) {
      page.node.ondragover = event => { event.preventDefault(); page.node.classList.add('drop'); };
      page.node.ondragleave = () => page.node.classList.remove('drop');
      page.node.ondrop = async event => {
        event.preventDefault();
        page.node.classList.remove('drop');
        const key = event.dataTransfer.getData('text/plain');
        const source = pages.find(column => column.issues.some(item => item.key === key));
        if (!source) return;
        try { await changeStatus(key, source, page); } catch (err) { notice(err.message); }
      };
    }
    columns.append(page.node);
  }
  await Promise.all(pages.map(page => reload(page)));
  return columns;
}

function newSprint(board) {
  const name = input('',{required:''}), goal = textarea();
  setModal('New sprint', form([label('Name',name),label('Goal',goal)], 'Create sprint', async () => {
    const created = await request(agile + '/sprint','POST',{ name:name.value,goal:goal.value,originBoardId:board.id });
    state.sprint = String(created.id); dialog.close(); await refresh();
  }));
}
async function dashboardView() {
  const dashboards = await allPages(api + '/dashboard');
  const selected = dashboards.find(item => item.id === state.dashboard) || dashboards[0];
  const options = select(dashboards.map(item => [item.id,item.name]), selected?.id);
  options.onchange = () => { state.dashboard = options.value; refresh(); };
  const top = title('Dashboards', selected && label('Dashboard',options), selected?.owner?.accountId === state.person.accountId && action('Edit dashboard', () => editDashboard(selected)), action('New dashboard',newDashboard,true));
  if (!selected) return [top, message('Create a dashboard from an issue filter.')];
  const data = await request('/ticket/dashboard/' + selected.id + '/data');
  const stats = group('tiles', ...stages.map(name => group('panel metric', el('span',name),el('strong',String(data.byStatus[name] || 0)))));
  const people = group('panel stack', el('h2','By assignee'), ...data.byAssignee.map(person => group('actions',el('span',person.displayName),el('strong',String(person.count)))));
  return [top, stats, people, el('h2','Issues'), data.issues.length ? issueTable(data.issues) : message('No issues match the dashboard filter.')];
}
async function newDashboard() {
  const filters = await allPages(api + '/filter/search');
  const name = input('',{required:''}), jql = input(issueQuery());
  const filter = select([['','Create a filter'], ...filters.map(item => [item.id,item.name])]);
  const shared = input('',{type:'checkbox'});
  setModal('New dashboard', form([label('Name',name),label('Saved filter',filter),label('Query for a new filter',jql),label('Share dashboard and new filter',shared)],'Create dashboard',async()=>{
    const entry = filter.value ? { id:filter.value } : await request(api + '/filter','POST',{ name:name.value,jql:jql.value,shared:shared.checked });
    const result = await request(api + '/dashboard','POST',{name:name.value,filterId:entry.id,shared:shared.checked});
    state.dashboard = result.id; dialog.close(); await refresh();
  }));
}
async function editDashboard(dashboard) {
  const filters = await allPages(api + '/filter/search');
  const selected = filters.find(item => item.id === dashboard.filterId);
  const name = input(dashboard.name,{required:''});
  const filter = select(filters.map(item => [item.id,item.name]),dashboard.filterId);
  const shared = input('',{type:'checkbox'}); shared.checked = dashboard.shared;
  const contents = [label('Name',name),label('Saved filter',filter),label('Share dashboard',shared)];
  const jql = input(selected?.jql || '');
  const owned = selected?.owner?.accountId === state.person.accountId;
  if (owned) contents.push(label('Query for the current filter',jql));
  const path = api + '/dashboard/' + dashboard.id;
  setModal('Edit dashboard',form(contents,'Save dashboard',async()=>{
    if (owned && jql.value !== selected.jql) await request(api + '/filter/' + selected.id,'PUT',{jql:jql.value});
    await request(path,'PUT',{name:name.value,filterId:filter.value,shared:shared.checked});
    dialog.close(); await refresh();
  }),action('Delete dashboard',async()=>{
    if (!confirm('Delete this dashboard?')) return;
    await request(path,'DELETE'); state.dashboard = ''; dialog.close(); await refresh();
  }));
}
async function tokenView() {
  const tokens = await request('/ticket/tokens');
  const name = input('',{required:'',maxlength:80});
  const create = form([label('Token name',name)],'Create token',async()=>{
    const result = await request('/ticket/tokens','POST',{name:name.value});
    const code = input(result.token,{readonly:''});
    code.onclick = () => code.select();
    setModal('API token created',block('Copy this token now. Save it in your credential manager.'),label('Token',code)); await refresh();
  });
  return [title('API tokens'), group('panel stack',create), ...tokens.map(item => group('panel actions',el('strong',item.name),
    block('Expires ' + shortDate(item.expires)),action('Revoke',async()=>{ await request('/ticket/tokens/' + encode(item.name),'DELETE'); await refresh(); })))];
}
async function adminView() {
  if (!state.person.admin) return [title('Administration'),message('Administrator access is required.')];
  const [registration, imported, google] = await Promise.all([
    request('/ticket/admin/registration'), allPages('/ticket/admin/imported-accounts'), request('/ticket/admin/google')
  ]);
  const googleEnabled = input('', { type: 'checkbox' }); googleEnabled.checked = google.enabled;
  const clientId = input(google.clientId, { maxlength: 512, autocomplete: 'off' });
  const clientSecret = input('', { type: 'password', maxlength: 512, autocomplete: 'new-password',
    placeholder: google.secretConfigured ? 'Saved · enter a new secret to replace it' : 'Google OAuth client secret' });
  const callback = input(google.redirectUrl, { readonly: '' });
  callback.onclick = () => callback.select();
  const googleSettings = group('panel stack', el('h2','Google sign-in'),form([
    label('Enable Google sign-in', googleEnabled), label('Client ID', clientId), label('Client secret', clientSecret),
    label('Authorized redirect URI', callback),
  ], 'Save Google settings',async()=>{
    const body = { enabled: googleEnabled.checked, clientId: clientId.value };
    if (clientSecret.value) body.clientSecret = clientSecret.value;
    await request('/ticket/admin/google','PUT',body);
    clientSecret.value = '';
    await refresh();
    notice('Google sign-in settings saved.');
  }));
  const mode = select([['manual','Manual'],['automatic','Automatic'],['disabled','Disabled']],registration.mode);
  const usernames = input('',{type:'checkbox'}); usernames.checked = registration.usernameEnabled;
  const registrationForm = form([label('Enable username sign-in for regular accounts',usernames),label('Registration mode',mode)],'Save sign-in settings',async()=>{
    await request('/ticket/admin/registration','PUT',{mode:mode.value,usernameEnabled:usernames.checked});
    notice('Sign-in settings saved.');
  });
  const people = registration.accounts.map(person => group('panel actions',el('strong',person.displayName),block(person.emailAddress || ''),
    block(person.registration), !person.admin && action(person.registration === 'active' ? 'Suspend' : 'Approve',async()=>{
      await request('/ticket/admin/accounts/' + person.accountId,'PUT',{state:person.registration === 'active' ? 'suspended' : 'active'}); await refresh();
    })));
  let membership;
  if (state.project) {
    const account = select([['','Choose an active account'],...registration.accounts.filter(a=>a.registration==='active').map(a=>[a.accountId,a.displayName])]);
    const role = select([['viewer','Viewer'],['member','Member'],['admin','Administrator'],['none','Remove access']],'member');
    membership = group('panel stack',el('h2',state.project.name + ' membership'),form([group('grid-form',label('Account',account),label('Role',role))], 'Save membership', async()=>{
      if (!account.value) throw new Error('Choose an account');
      await request('/ticket/project/' + state.project.id + '/members/' + account.value,'PUT',{role:role.value});notice('Project membership saved');
    }));
  }
  let reconciliation;
  if (imported.length) {
    const source = select(imported.map(a => [a.accountId, a.emailAddress ? a.displayName + ' · ' + a.emailAddress : a.displayName]), imported[0].accountId);
    const target = select([['','Choose an active account'],...registration.accounts.filter(a => a.registration === 'active').map(a => [a.accountId,a.displayName])]);
    const restore = input('', { type: 'checkbox' });
    reconciliation = group('panel stack',el('h2','Link imported identities'), form([
      group('grid-form',label('Imported identity',source),label('Ticket account',target)),label('Restore imported project memberships',restore),
    ],'Link identity',async()=>{
      if (!target.value) throw new Error('Choose an active Ticket account');
      await request('/ticket/admin/imported-accounts/' + source.value,'PUT',{accountId:target.value,restoreMemberships:restore.checked});
      await refresh();
    }));
  }
  return [title('Settings', action('New project',newProject),
    state.person.localAdmin && action('Change admin password',() => setModal('Change admin password',passwordForm('Update password')))),
    googleSettings, group('panel stack',registrationForm),membership,reconciliation,el('h2','Accounts'),...people].filter(Boolean);
}
session().catch(error => main.replaceChildren(el('p',error.message,{class:'muted-error'})));
