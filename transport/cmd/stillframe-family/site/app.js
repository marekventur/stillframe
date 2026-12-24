// SPDX-License-Identifier: GPL-3.0-or-later
'use strict';

const $ = (id) => document.getElementById(id);
const maxPhotos = 30;
const maxPhotoSide = 2560;
const state = {
  people: [], person: '', gallery: null, filter: 'all', request: null,
  chosen: [], composing: false, busy: '', open: null,
};

const count = (n) => (n === 1 ? '1 Foto' : `${n} Fotos`);

function element(tag, className, text) {
  const node = document.createElement(tag);
  if (className) node.className = className;
  if (text) node.textContent = text;
  return node;
}

async function api(path, { method = 'GET', body, signal } = {}) {
  const options = { method, body, signal };
  if (body && !(body instanceof FormData)) {
    options.body = JSON.stringify(body);
    options.headers = { 'Content-Type': 'application/json' };
  }
  let response;
  try {
    response = await fetch(`/api/${path}`, options);
  } catch (error) {
    if (error.name === 'AbortError') throw error;
    throw new Error('Keine Verbindung. Bitte prüfe dein Internet und versuche es noch einmal.');
  }
  if (response.status === 401) {
    location.assign('/login');
    return new Promise(() => {}); // The page is about to change.
  }
  if (response.ok && response.headers.get('Content-Type')?.startsWith('image/')) return response.blob();
  const data = await response.json().catch(() => null);
  if (!response.ok || !data) throw new Error(data?.error || 'Das hat nicht geklappt. Bitte versuche es noch einmal.');
  return data;
}

function say(id, text = '', isError = false) {
  const node = $(id);
  node.textContent = text;
  node.classList.toggle('error', isError);
  node.hidden = !text;
}

// ---------- Who is using this device ----------

const me = () => state.people.find(({ id }) => id === state.person);

function showPerson() {
  const person = me();
  $('who').hidden = !person;
  $('who').textContent = person?.name || '';
  $('who').setAttribute('aria-label', `Du bist ${person?.name}. Name ändern`);
  const unpaired = person && !person.paired;
  const viewer = state.people.find((p) => p.viewer);
  say('notice', unpaired ? `„${person.name}“ ist noch nicht mit dem Bilderrahmen verbunden. Bitte sag ${viewer.name} Bescheid.` : '');
}

function choosePerson() {
  if (state.busy) return;
  $('people').replaceChildren(...state.people.map((person) => {
    const node = element('button', '', person.name);
    node.type = 'button';
    node.setAttribute('aria-pressed', String(person.id === state.person));
    node.addEventListener('click', async () => {
      try {
        await api('person', { method: 'PUT', body: { id: person.id } });
      } catch (error) {
        $('personTitle').textContent = error.message;
        return;
      }
      state.person = person.id;
      $('personDialog').close();
      showPerson();
      update();
      loadGallery();
    });
    return node;
  }));
  $('personTitle').textContent = 'Wer bist du?';
  $('logout').hidden = !state.person;
  $('personDialog').showModal();
}
$('who').addEventListener('click', choosePerson);
$('personDialog').addEventListener('cancel', (event) => { if (!state.person) event.preventDefault(); });
$('personDialog').addEventListener('close', () => { if (!state.person) choosePerson(); });

// ---------- Photos on the frame ----------

async function loadGallery() {
  state.request?.abort();
  const { signal } = state.request = new AbortController();
  if (!state.gallery) $('empty').textContent = 'Die Fotos werden geladen …';
  try {
    const gallery = await api('photos', { signal });
    if (signal.aborted) return;
    gallery.photos.sort((a, b) => b.uploadDate - a.uploadDate);
    state.gallery = gallery;
    showGallery();
  } catch (error) {
    if (signal.aborted) return;
    state.gallery = null;
    $('grid').replaceChildren();
    $('tabs').hidden = true;
    const retry = element('button', 'btn', 'Noch einmal versuchen');
    retry.type = 'button';
    retry.addEventListener('click', loadGallery);
    $('empty').replaceChildren(element('p', '', error.message), retry);
  }
}

const day = (time) => new Date(time).toLocaleDateString('de-DE', { day: 'numeric', month: 'long', year: 'numeric' });

function describe(photo) {
  const parts = [];
  if (photo.by) parts.push(photo.mine ? 'Von dir' : `Von ${photo.by}`);
  if (photo.uploadDate > 0) parts.push(`geschickt am ${day(photo.uploadDate)}`);
  const text = parts.join(', ') || 'Foto';
  return text[0].toUpperCase() + text.slice(1);
}

function showGallery() {
  const { canView, photos } = state.gallery;
  const mine = photos.filter((photo) => photo.mine);
  if (!mine.length) state.filter = 'all';
  $('tabs').hidden = !mine.length;
  for (const tab of $('tabs').children) tab.setAttribute('aria-pressed', String(tab.dataset.filter === state.filter));
  const shown = state.filter === 'mine' ? mine : photos;
  $('grid').replaceChildren(...shown.map((photo) => {
    const tile = element('button', 'tile');
    tile.type = 'button';
    tile.setAttribute('aria-label', describe(photo));
    const image = element('img');
    image.alt = '';
    image.loading = 'lazy';
    image.addEventListener('error', () => image.classList.add('failed'));
    image.src = `/api/photos/${photo.id}?klein`;
    tile.append(image);
    if (photo.by) tile.append(element('span', 'by', photo.mine ? 'Du' : photo.by));
    tile.addEventListener('click', () => openPhoto(photo));
    return tile;
  }));
  $('empty').textContent = shown.length ? ''
    : canView ? 'Noch keine Fotos auf dem Bilderrahmen.' : 'Die Fotos auf dem Bilderrahmen sind noch nicht freigegeben. Schicken kannst du trotzdem.';
}

$('tabs').addEventListener('click', ({ target }) => {
  if (!target.dataset.filter) return;
  state.filter = target.dataset.filter;
  showGallery();
});

async function openPhoto(photo) {
  const open = state.open = { photo, blob: null };
  $('photo').src = `/api/photos/${photo.id}?klein`;
  $('photoTitle').textContent = describe(photo);
  $('delete').hidden = !(photo.mine && state.gallery.canDelete);
  $('save').disabled = true;
  $('photoStatus').textContent = 'Das große Foto wird geladen …';
  $('photoDialog').showModal();
  try {
    const blob = await api(`photos/${photo.id}`);
    if (state.open !== open) return;
    open.blob = blob;
    open.url = URL.createObjectURL(blob);
    const big = new Image();
    big.src = open.url;
    // A photo this browser cannot show can still be saved.
    if (await big.decode().then(() => true, () => false) && state.open === open) $('photo').src = open.url;
    if (state.open !== open) return;
    $('save').disabled = false;
    $('photoStatus').textContent = '';
  } catch (error) {
    if (state.open === open) $('photoStatus').textContent = error.message;
  }
}

$('photoDialog').addEventListener('close', () => {
  if (state.open?.url) URL.revokeObjectURL(state.open.url);
  state.open = null;
  $('photo').removeAttribute('src');
});
$('photoDialog').addEventListener('cancel', (event) => { if (state.busy) event.preventDefault(); });
$('close').addEventListener('click', () => $('photoDialog').close());

$('save').addEventListener('click', async () => {
  const { photo, blob, url } = state.open;
  const type = { 'image/jpeg': 'jpg', 'image/png': 'png', 'image/gif': 'gif', 'image/webp': 'webp' }[blob.type] || 'heic';
  const file = new File([blob], `bilderrahmen-${photo.id}.${type}`, { type: blob.type });
  // On a phone, sharing is the way into the photo library.
  if (matchMedia('(pointer: coarse)').matches && navigator.canShare?.({ files: [file] })) {
    await navigator.share({ files: [file] }).catch(() => {});
    return;
  }
  const link = element('a');
  link.href = url;
  link.download = file.name;
  link.click();
});

$('delete').addEventListener('click', async () => {
  const { photo } = state.open;
  const dialog = $('confirmDialog');
  dialog.returnValue = 'no';
  dialog.showModal();
  await new Promise((resolve) => { dialog.addEventListener('close', resolve, { once: true }); });
  if (dialog.returnValue !== 'yes' || state.open?.photo !== photo) return;
  state.busy = 'delete';
  for (const node of $('photoDialog').querySelectorAll('button')) node.disabled = true;
  $('photoStatus').textContent = 'Das Foto wird gelöscht …';
  let failed = '';
  try {
    await api(`photos/${photo.id}`, { method: 'DELETE' });
  } catch (error) {
    failed = error.message;
  }
  state.busy = '';
  for (const node of $('photoDialog').querySelectorAll('button')) node.disabled = false;
  $('save').disabled = !state.open.blob;
  $('photoStatus').textContent = failed;
  if (failed) return;
  $('photoDialog').close();
  state.gallery.photos = state.gallery.photos.filter((other) => other !== photo);
  showGallery();
  say('status', 'Das Foto ist gelöscht.');
});

// ---------- Choosing photos ----------

async function isHEIC(file) {
  const type = new TextDecoder('latin1').decode(await file.slice(4, 12).arrayBuffer());
  return /^ftyp(hei[cxms]|hev[cxms]|mif1|msf1)$/.test(type);
}

// The worker is ended after each photo, which frees its memory.
function convertHEIC(file) {
  return new Promise((resolve, reject) => {
    const worker = new Worker('/heic-worker.js');
    const finish = (jpeg) => {
      worker.terminate();
      if (jpeg) resolve(jpeg);
      else reject(new Error('HEIC'));
    };
    worker.addEventListener('message', ({ data }) => finish(data));
    worker.addEventListener('error', () => finish(null));
    worker.postMessage({ file, maxSide: maxPhotoSide });
  });
}

async function decoded(url) {
  const image = new Image();
  image.src = url;
  await image.decode();
  return image;
}

// Returns a JPEG small enough for the frame. Safari opens HEIC itself; other
// browsers need the converter.
async function toJPEG(file) {
  const url = URL.createObjectURL(file);
  let image;
  try {
    image = await decoded(url);
  } catch (error) {
    if (!await isHEIC(file)) throw error;
    return convertHEIC(file);
  } finally {
    // The picture stays drawable once it is decoded.
    URL.revokeObjectURL(url);
  }
  const ratio = Math.min(1, maxPhotoSide / Math.max(image.naturalWidth, image.naturalHeight));
  const canvas = element('canvas');
  canvas.width = Math.max(1, Math.round(image.naturalWidth * ratio));
  canvas.height = Math.max(1, Math.round(image.naturalHeight * ratio));
  const context = canvas.getContext('2d', { alpha: false });
  context.fillStyle = '#fff';
  context.fillRect(0, 0, canvas.width, canvas.height);
  context.imageSmoothingQuality = 'high';
  context.drawImage(image, 0, 0, canvas.width, canvas.height);
  const jpeg = await new Promise((resolve) => { canvas.toBlob(resolve, 'image/jpeg', 0.9); });
  canvas.width = canvas.height = 0; // iPhones run out of canvas memory otherwise.
  if (!jpeg) throw new Error('JPEG');
  return jpeg;
}

// The JPEG no longer holds the date the photo was taken, so it is sent along.
async function dateTaken(file) {
  try {
    const { exif } = await globalThis.ExifReader.load(file, {
      expanded: true, includeTags: { exif: ['DateTimeOriginal', 'OffsetTimeOriginal'] },
    });
    const parts = /^(\d{4}):(\d{2}):(\d{2}) (\d{2}:\d{2}:\d{2})$/.exec(exif?.DateTimeOriginal?.value?.[0]?.trim());
    if (!parts) return 0;
    const iso = `${parts[1]}-${parts[2]}-${parts[3]}T${parts[4]}`;
    const offset = exif.OffsetTimeOriginal?.value?.[0]?.trim() || '';
    const time = Date.parse(iso + (/^[+-]\d{2}:\d{2}$/.test(offset) ? offset : ''));
    return time > 0 ? time : 0;
  } catch {
    return 0;
  }
}

async function addFiles(files) {
  if (state.busy || !files.length) return;
  state.busy = 'open';
  let failed = 0;
  let left = 0;
  for (const [index, file] of files.entries()) {
    if (state.chosen.length === maxPhotos) {
      left = files.length - index;
      break;
    }
    say('status', files.length === 1 ? 'Das Foto wird vorbereitet …' : `Foto ${index + 1} von ${files.length} wird vorbereitet …`);
    update();
    try {
      const jpeg = await toJPEG(file);
      state.chosen.push({ jpeg, date: await dateTaken(file), url: URL.createObjectURL(jpeg) });
    } catch {
      failed++;
    }
  }
  state.busy = '';
  const notes = [];
  if (failed) notes.push(`${failed === 1 ? 'Eine Datei konnte' : `${failed} Dateien konnten`} nicht als Foto geöffnet werden.`);
  if (left) notes.push(`Mehr als ${maxPhotos} Fotos auf einmal gehen nicht. Schick die übrigen bitte danach.`);
  say('status', notes.join(' '), Boolean(notes.length));
  compose(Boolean(state.chosen.length));
  showChosen();
}

function removeChosen(entry) {
  state.chosen = state.chosen.filter((other) => other !== entry);
  URL.revokeObjectURL(entry.url);
}

function showChosen() {
  $('chosen').replaceChildren(...state.chosen.map((entry, index) => {
    const tile = element('div', 'tile');
    const image = element('img');
    image.src = entry.url;
    image.alt = `Ausgewähltes Foto ${index + 1}`;
    const remove = element('button', 'remove');
    remove.type = 'button';
    remove.disabled = Boolean(state.busy);
    remove.setAttribute('aria-label', `Foto ${index + 1} doch nicht schicken`);
    remove.addEventListener('click', () => {
      removeChosen(entry);
      compose(Boolean(state.chosen.length));
      showChosen();
    });
    tile.append(image, remove);
    return tile;
  }));
  update();
}

function compose(on) {
  if (state.composing === on) return;
  state.composing = on;
  $('draft').hidden = !on;
  $('gallery').hidden = on;
  update();
  scrollTo(0, 0);
  if (on) $('draftTitle').focus({ preventScroll: true });
}

function update() {
  const n = state.chosen.length;
  const busy = Boolean(state.busy);
  const main = $('main');
  main.textContent = !state.composing ? 'Fotos schicken' : state.busy === 'send' ? 'Wird geschickt …' : `${count(n)} schicken`;
  main.disabled = busy || (state.composing && !me()?.paired);
  $('cancel').hidden = !state.composing || busy;
  $('draftTitle').textContent = `${count(n)} ausgewählt`;
  $('captionLabel').textContent = n > 1 ? 'Bildunterschrift für alle Fotos (freiwillig)' : 'Bildunterschrift (freiwillig)';
  $('addMore').disabled = busy || n >= maxPhotos;
  $('caption').disabled = $('fit').disabled = $('who').disabled = busy;
  const whole = $('fit').checked;
  $('fitHelp').textContent = whole ? 'Nichts wird abgeschnitten.' : 'Das Foto füllt den Bildschirm. Am Rand kann etwas fehlen.';
  $('chosen').classList.toggle('whole', whole);
}

$('files').addEventListener('change', ({ currentTarget }) => {
  const files = [...currentTarget.files];
  currentTarget.value = '';
  addFiles(files);
});
$('addMore').addEventListener('click', () => $('files').click());
$('fit').addEventListener('change', update);
$('cancel').addEventListener('click', () => {
  state.chosen.forEach(removeChosen);
  say('status');
  compose(false);
  showChosen();
});
$('main').addEventListener('click', () => {
  if (state.composing) send();
  else $('files').click();
});

// ---------- Sending ----------

async function send() {
  const total = state.chosen.length;
  if (state.busy || !total) return;
  state.busy = 'send';
  showChosen();
  let sent = 0;
  let problem = '';
  try {
    for (const entry of [...state.chosen]) {
      say('status', total === 1 ? 'Das Foto wird geschickt …' : `Foto ${sent + 1} von ${total} wird geschickt …`);
      const body = new FormData();
      body.append('caption', $('caption').value.trim());
      body.append('fit', String($('fit').checked));
      if (entry.date) body.append('photoDate', String(entry.date));
      body.append('photo', entry.jpeg, 'photo.jpg');
      await api('photos', { method: 'POST', body });
      sent++;
      removeChosen(entry);
      showChosen();
    }
  } catch (error) {
    problem = error.message;
  }
  state.busy = '';
  if (problem) {
    say('status', `${sent ? `${sent} von ${total} Fotos sind angekommen. ` : ''}${problem}`, true);
  } else {
    $('caption').value = '';
    say('status', total === 1 ? 'Dein Foto ist auf dem Bilderrahmen.' : `Deine ${total} Fotos sind auf dem Bilderrahmen.`);
    compose(false);
  }
  showChosen();
  if (sent) loadGallery();
}
addEventListener('beforeunload', (event) => { if (state.busy === 'send') event.preventDefault(); });

// ---------- Start ----------

async function start() {
  try {
    Object.assign(state, await api('status'));
  } catch (error) {
    const retry = element('button', 'btn', 'Noch einmal versuchen');
    retry.type = 'button';
    retry.addEventListener('click', () => location.reload());
    $('empty').replaceChildren(element('p', '', error.message), retry);
    return;
  }
  showPerson();
  update();
  if (state.person) loadGallery();
  else choosePerson();
}
start();
