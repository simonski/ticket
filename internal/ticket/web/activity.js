const ranges = [['3h', '3 hours'], ['6h', '6 hours'], ['12h', '12 hours'], ['1d', '1 day'],
  ['1w', '1 week'], ['2w', '2 weeks'], ['1m', '1 month']];

export function activityPanel({ el, group, action, select, label, stages }, settings, changeSettings) {
  const range = select(ranges, settings.range);
  const modes = new Map();
  let pending = false;
  let currentChart, projects, selectedProject;
  const track = group('chart-track');
  const key = group('chart-legend', ...stages.map((stage, index) => el('span', stage, { 'data-stage': index })));
  const details = el('p', '', { class: 'chart-details', 'aria-live': 'polite' });
  const projectPicker = select([]);
  const projectControl = label('Project', projectPicker);
  const visibility = action('Hide chart', () => change({ chartHidden: !settings.chartHidden }));
  const content = group('chart-content', track, key, details);
  content.id = 'overview-chart';
  visibility.setAttribute('aria-controls', content.id);
  const heading = el('h2', 'Project activity');
  const controls = group('chart-controls');
  for (const [mode, name] of [['activity', 'Activity'], ['burndown', 'Burndown']]) {
    const button = action(name, () => change({ mode }));
    modes.set(mode, button);
    controls.append(button);
  }
  controls.append(label('Range', range), visibility);
  const node = group('activity-panel', group('chart-header', heading, controls), projectControl, content);

  async function change(values) {
    pending = true;
    setControls();
    try { await changeSettings(values); }
    finally {
      pending = false;
      setControls();
    }
  }

  function setControls() {
    range.value = settings.range;
    range.disabled = settings.chartHidden || pending;
    visibility.disabled = pending;
    visibility.textContent = settings.chartHidden ? 'Show chart' : 'Hide chart';
    visibility.setAttribute('aria-expanded', String(!settings.chartHidden));
    for (const [mode, button] of modes) {
      button.setAttribute('aria-pressed', String(mode === settings.mode));
      button.disabled = settings.chartHidden || pending;
    }
  }

  range.onchange = () => change({ range: range.value });
  projectPicker.onchange = () => {
    selectedProject = projectPicker.value;
    renderChart();
  };

  function renderChart() {
    const chart = currentChart;
    const isBurndown = settings.mode === 'burndown';
    content.hidden = settings.chartHidden;
    projectControl.hidden = settings.chartHidden || !isBurndown || !projects.length;
    heading.textContent = isBurndown ? 'Project burndown' : 'Project activity';
    if (!chart || !projects.length) {
      track.replaceChildren();
      track.hidden = key.hidden = true;
      details.textContent = 'Project activity appears here when a project is available.';
      return;
    }

    track.hidden = key.hidden = false;
    const step = chart.bucketSeconds * 1000;
    const start = Date.parse(chart.start);
    const day = chart.bucketSeconds >= 86400;
    const format = new Intl.DateTimeFormat(undefined, day
      ? { month: 'short', day: 'numeric', timeZone: 'UTC' }
      : { hour: 'numeric', minute: '2-digit' });
    const timeAt = index => format.format(start + step * index);
    const ticks = group('chart-axis');
    const rowLength = Object.values(chart.values)[0].length;
    const rows = isBurndown ? projects.filter(({ project }) => project.key === selectedProject) : projects;
    track.style.setProperty('--buckets', rowLength);
    const chartRows = rows.map(({ project }) => {
      const buckets = chart.values[project.key];
      const total = counts => counts.reduce((sum, value) => sum + value, 0);
      const scale = Math.max(1, ...buckets.map(total));
      const row = group(isBurndown ? 'chart-row burndown-row' : 'chart-row',
        !isBurndown && el('span', project.name, { class: 'chart-project', title: project.name }));
      for (const [index, counts] of buckets.entries()) {
        const summary = `${project.name}, ${timeAt(index)}. ${stages.map((name, stage) => `${name} ${counts[stage]}`).join(', ')}.`;
        if (!isBurndown && total(counts) === 0) {
          row.append(el('span', '', { class: 'chart-cell empty-cell', 'aria-hidden': 'true' }));
          continue;
        }
        const cell = el('button', '', { type: 'button', class: 'chart-cell', title: summary, 'aria-label': summary });
        cell.dataset.chartPoint = project.key + ':' + index;
        cell.onclick = () => { details.textContent = summary; };
        if (isBurndown) {
          for (const [stage, count] of counts.entries()) {
            const segment = el('span', '', { 'data-stage': stage, 'aria-hidden': 'true' });
            segment.style.height = `${100 * count / scale}%`;
            cell.append(segment);
          }
        } else {
          for (const [stage, count] of counts.entries()) {
            if (count) cell.append(el('span', '', { 'data-stage': stage, 'aria-hidden': 'true' }));
          }
        }
        row.append(cell);
      }
      return row;
    });
    const active = track.contains(document.activeElement) && document.activeElement.dataset.chartPoint;
    if (!isBurndown) ticks.classList.add('with-projects');
    ticks.append(el('span', timeAt(0)), el('span', timeAt(Math.floor(rowLength / 2))), el('span', timeAt(rowLength - 1)));
    track.classList.toggle('is-burndown', isBurndown);
    track.replaceChildren(...chartRows, ticks);
    details.textContent = isBurndown ? 'Select a bar for counts. Completed work is shown alongside open issues.'
      : 'Select a cell to see active issues in that period, grouped by current status.';
    if (active) track.querySelector(`[data-chart-point="${CSS.escape(active)}"]`)?.focus({ preventScroll: true });
  }
  return {
    node,
    get pending() { return pending; },
    render(chart, values) {
      currentChart = chart;
      projects = values;
      if (!projects.some(({ project }) => project.key === selectedProject)) selectedProject = projects[0]?.project.key;
      projectPicker.replaceChildren(...projects.map(({ project }) => el('option', project.name, { value: project.key })));
      projectPicker.value = selectedProject || '';
      setControls();
      renderChart();
    },
  };
}
