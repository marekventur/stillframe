// SPDX-License-Identifier: GPL-3.0-or-later
'use strict';

const $ = (id) => document.getElementById(id);
let lastCode = '';

function element(tag, className, text) {
  const node = document.createElement(tag);
  if (className) node.className = className;
  if (text) node.textContent = text;
  return node;
}

function say(text, isError = false) {
  $('status').hidden = !text;
  $('status').textContent = text;
  $('status').classList.toggle('error', isError);
}

async function api(path, method, body) {
  const response = await fetch(`/api/${path}`, {
    method, body: body && JSON.stringify(body), headers: body ? { 'Content-Type': 'application/json' } : {},
  });
  const data = await response.json();
  if (!response.ok) throw new Error(data.error);
  return data;
}

async function run(waiting, done, action) {
  say(waiting);
  document.querySelectorAll('button, input').forEach((node) => { node.disabled = true; });
  try {
    await action();
    say(done);
  } catch (error) {
    say(error.message, true);
  }
  document.querySelectorAll('button, input').forEach((node) => { node.disabled = false; });
  await show();
}

async function show() {
  const { people } = await api('status', 'GET');
  const viewer = people.find((person) => person.viewer);
  $('accessHelp').textContent = `Läuft für alle über die Verbindung von ${viewer.name}. Jemand muss beide Anfragen direkt am Bilderrahmen bestätigen, eine nach der anderen.`;
  $('view').disabled = $('manage').disabled = !viewer.paired;
  $('rows').replaceChildren(...people.map(({ id, name, paired }) => {
    const row = element('section', 'row');
    row.append(element('h2', '', name));
    if (paired) {
      const remove = element('button', 'link', 'Verbindung entfernen');
      remove.type = 'button';
      remove.addEventListener('click', () => {
        if (confirm(`${name} trennen? Danach ist ein neuer Code nötig.`)) {
          run('Einen Moment …', `${name} ist getrennt.`, () => api(`pairings/${id}`, 'DELETE'));
        }
      });
      row.append(element('p', 'ok', 'Verbunden'), remove);
      return row;
    }
    const form = element('form');
    const input = element('input', 'code');
    input.inputMode = 'numeric';
    input.autocomplete = 'off';
    input.placeholder = 'Code';
    input.required = true;
    input.value = lastCode;
    input.setAttribute('aria-label', `Code für ${name}`);
    form.append(input, element('button', 'btn primary', 'Verbinden'));
    form.addEventListener('submit', (event) => {
      event.preventDefault();
      const code = input.value.replace(/\D/g, '');
      lastCode = code;
      run(`${name} wird verbunden …`, `${name} ist verbunden.`, () => api(`pairings/${id}`, 'POST', { code }));
    });
    row.append(form);
    return row;
  }));
}

$('view').addEventListener('click', () => run('Bitte jetzt am Bilderrahmen zustimmen (bis zu 90 Sekunden) …', 'Ansehen ist erlaubt.', () => api('access', 'POST', { manage: false })));
$('manage').addEventListener('click', () => run('Bitte jetzt am Bilderrahmen zustimmen (bis zu 90 Sekunden) …', 'Löschen ist erlaubt.', () => api('access', 'POST', { manage: true })));
show().catch((error) => say(error.message, true));
