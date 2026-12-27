// SPDX-License-Identifier: GPL-3.0-or-later
'use strict';

const $ = (id) => document.getElementById(id);
const maxPhotos = 30;
const maxPhotoSide = 2560;
const sameSending = 10 * 60_000;
const state = {
  people: [], person: '',
  view: '', back: 'gallery', // The view on screen, and the one behind the names.
  gallery: null, filter: 'all', year: '', request: null,
  shown: [], waiting: [], // The photos in order, and the groups not on the page yet.
  chosen: [], busy: '', open: null,
};

const count = (n) => (n === 1 ? '1 Foto' : `${n} Fotos`);
const me = () => state.people.find(({ id }) => id === state.person);

function element(tag, className, text) {
  const node = document.createElement(tag);
  if (className) node.className = className;
  if (text) node.textContent = text;
  return node;
}

function icon(name) {
  const svg = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
  const use = document.createElementNS('http://www.w3.org/2000/svg', 'use');
  svg.setAttribute('aria-hidden', 'true');
  use.setAttribute('href', `#i-${name}`);
  svg.append(use);
  return svg;
}

function button(className, label, action) {
  const node = element('button', className, label);
  node.type = 'button';
  node.addEventListener('click', action);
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
  if (!response.ok || !data) {
    const error = new Error(data?.error || 'Das hat nicht geklappt. Bitte versuche es noch einmal.');
    error.unconfirmed = data?.unconfirmed;
    throw error;
  }
  return data;
}

function say(id, text = '') {
  $(id).textContent = text;
  $(id).hidden = !text;
}

// The line above the gallery. It is about the last action only.
let messageTimer;
function announce(text = '', ...extra) {
  clearTimeout(messageTimer);
  say('message', text);
  $('message').prepend(...extra);
  if (text) messageTimer = setTimeout(announce, 8000);
}

function ask(title, text, no, yes, danger = false) {
  const dialog = $('question');
  $('questionTitle').textContent = title;
  $('questionText').textContent = text;
  $('questionText').hidden = !text;
  $('questionNo').textContent = no;
  $('questionYes').textContent = yes;
  $('questionYes').classList.toggle('danger', danger);
  dialog.returnValue = 'no';
  dialog.showModal();
  return new Promise((resolve) => {
    dialog.addEventListener('close', () => resolve(dialog.returnValue === 'yes'), { once: true });
  });
}

// ---------- Moving between views ----------

// Everything opened from the gallery adds a step to the browser's history, so a
// phone's back button closes it instead of leaving the page.
function show(view) {
  state.view = view;
  for (const id of ['names', 'gallery', 'draft']) $(id).hidden = id !== view;
  scrollTo(0, 0);
  $(view).querySelector('h1').focus({ preventScroll: true });
  update();
}

function open(view) {
  history.pushState(null, '');
  show(view);
}

let discard = false; // The draft may go without asking.
let park = false; // The draft stays, while the gallery is on screen.
addEventListener('popstate', async () => {
  const dialog = document.querySelector('.question[open]');
  if (dialog) {
    dialog.close();
    history.pushState(null, '');
    return;
  }
  if ($('photoView').open) {
    if (state.busy) history.pushState(null, '');
    else $('photoView').close();
    return;
  }
  if (state.view === 'names' && state.person) {
    show(state.back);
    return;
  }
  if (state.view !== 'draft') return;
  if (park) {
    park = false;
    show('gallery');
    return;
  }
  const written = state.chosen.length > 1 || $('caption').value.trim();
  if (!discard && (state.busy || written)) {
    history.pushState(null, ''); // Stay for now.
    if (state.busy || !await ask('Auswahl verwerfen?', '', 'Weiter bearbeiten', 'Verwerfen', true)) return;
    discard = true;
    history.back();
    return;
  }
  discard = false;
  clearDraft();
  show('gallery');
});

const goBack = () => history.back();

// ---------- Who is using this device ----------

function showNames() {
  if (state.busy) return;
  announce();
  say('namesError');
  $('namesBack').hidden = $('logout').hidden = !state.person;
  $('people').replaceChildren(...state.people.map((person) => {
    const item = element('li');
    const choose = button('', person.name, () => choosePerson(person));
    if (person.id === state.person) {
      choose.append(icon('check'));
      choose.setAttribute('aria-current', 'true');
    }
    item.append(choose);
    return item;
  }));
  if (!state.person) {
    show('names');
    return;
  }
  state.back = state.view;
  open('names');
}

async function choosePerson(person) {
  try {
    await api('person', { method: 'PUT', body: { id: person.id } });
  } catch (error) {
    say('namesError', error.message);
    return;
  }
  const first = !state.person;
  // A greeting written by one person must not go out under another's name. In
  // the draft itself, the change is on purpose.
  if (state.back !== 'draft' && person.id !== state.person) {
    $('caption').value = '';
    for (const entry of state.chosen) entry.caption = null;
  }
  state.person = person.id;
  state.filter = 'all';
  state.year = '';
  if (first) show('gallery');
  else goBack();
  loadGallery();
}
$('who').addEventListener('click', showNames);
$('changeSender').addEventListener('click', showNames);
$('namesBack').addEventListener('click', goBack);
$('logout').addEventListener('submit', async (event) => {
  event.preventDefault();
  if (await ask('Auf diesem Gerät abmelden?', 'Danach brauchst du wieder das Familien-Passwort.', 'Angemeldet bleiben', 'Abmelden')) event.target.submit();
});

// ---------- Photos on the frame ----------

$('retry').addEventListener('click', async () => {
  $('retry').disabled = true;
  $('retry').textContent = 'Wird versucht …';
  await loadGallery();
  $('retry').disabled = false;
  $('retry').textContent = 'Noch einmal versuchen';
});

async function loadGallery() {
  state.request?.abort();
  const { signal } = state.request = new AbortController();
  if (!state.gallery) {
    $('posts').replaceChildren(element('div', 'waiting'), element('div', 'waiting'));
    $('empty').textContent = 'Fotos werden geladen …';
  }
  try {
    const gallery = await api('photos', { signal });
    if (signal.aborted) return;
    state.gallery = gallery;
    const [width, height] = gallery.screen || [];
    if (width && height) $('chosen').style.setProperty('--frame', width / height);
    showGallery();
  } catch (error) {
    if (signal.aborted) return;
    state.gallery = null;
    $('offline').hidden = true;
    $('posts').replaceChildren();
    $('tabs').hidden = true;
    $('empty').replaceChildren(element('p', '', error.message), button('text', 'Noch einmal versuchen', loadGallery));
  }
}

function day(time) {
  const date = new Date(time);
  const today = new Date();
  const midnight = (d) => new Date(d.getFullYear(), d.getMonth(), d.getDate());
  const days = Math.round((midnight(today) - midnight(date)) / 86_400_000);
  if (days <= 0) return 'Heute';
  if (days === 1) return 'Gestern';
  if (days < 7) return date.toLocaleDateString('de-DE', { weekday: 'long' });
  const year = date.getFullYear() === today.getFullYear() ? undefined : 'numeric';
  return date.toLocaleDateString('de-DE', { day: 'numeric', month: 'long', year });
}

const month = (time) => (time > 0 ? new Date(time).toLocaleDateString('de-DE', { month: 'long', year: 'numeric' }) : 'Ohne Datum');
const from = (photo) => (photo.mine ? 'Von dir' : `Von ${photo.by}`);
const ratio = (photo) => photo.width / photo.height || 1.5;

// Photos that somebody sent together belong together. Of all others only the
// date is known, so those go by month.
function groupPhotos(photos) {
  const groups = [];
  for (const photo of [...photos].sort((a, b) => b.uploadDate - a.uploadDate)) {
    const group = groups.at(-1);
    const last = group?.photos.at(-1);
    const together = last && last.by === photo.by && (photo.by
      ? last.uploadDate - photo.uploadDate < sameSending
      : month(last.uploadDate) === month(photo.uploadDate));
    if (together) group.photos.push(photo);
    else groups.push({ by: photo.by, photos: [photo], parts: [] });
  }
  for (const group of groups) if (group.by) group.photos.reverse(); // In the order they were sent.
  return groups;
}

// Within a sending, neighbours with the same text share it.
function byCaption(photos) {
  const runs = [];
  for (const photo of photos) {
    if (runs.at(-1)?.[0].caption === photo.caption) runs.at(-1).push(photo);
    else runs.push([photo]);
  }
  return runs;
}

// Rows of photos in their own shapes, never cropped.
function rows(photos) {
  if (photos.length === 1) return [photos];
  if (photos.length === 3 && photos.every((photo) => ratio(photo) < 1)) return [photos];
  const perRow = photos.length > 6 ? 3 : 2;
  const rest = [...photos];
  const result = [];
  if (perRow === 2 && rest.length % 2) {
    const wide = rest.findIndex((photo) => ratio(photo) >= 1);
    if (wide >= 0) result.push(rest.splice(wide, 1));
  }
  while (rest.length) {
    // Rather a row of three than one photo left over.
    result.push(rest.splice(0, rest.length === 3 ? 3 : perRow === 3 && rest.length === 4 ? 2 : perRow));
  }
  return result;
}

// Loads a photo when it comes near the screen, and gives up on it when it is
// scrolled past before it arrived: the frame delivers them one at a time.
const nearby = new IntersectionObserver((entries) => {
  for (const { target, isIntersecting } of entries) {
    const image = target.firstElementChild;
    if (isIntersecting) {
      image.classList.remove('failed');
      if (!image.src) image.src = image.dataset.src;
    } else if (image.complete && image.naturalWidth) nearby.unobserve(target);
    else image.removeAttribute('src');
  }
}, { rootMargin: '400px 0px' });

function photoButton(photo) {
  const node = button('photo', '', () => openPhoto(photo));
  node.setAttribute('aria-label', [photo.by && from(photo), day(photo.uploadDate), photo.caption, 'Foto ansehen'].filter(Boolean).join(', '));
  node.style.setProperty('--r', ratio(photo));
  node.classList.toggle('tall', ratio(photo) < 1);
  const image = element('img');
  image.alt = '';
  image.addEventListener('error', () => image.classList.add('failed'));
  image.dataset.src = `/api/photos/${photo.id}?klein`;
  node.append(image);
  nearby.observe(node);
  return node;
}

const yearOf = (photo) => String(new Date(photo.uploadDate).getFullYear());

function showGallery(keepPlace = false) {
  const { canView, offline, photos } = state.gallery;
  $('offline').hidden = !offline;
  const mine = photos.filter((photo) => photo.mine);
  if (!mine.length) state.filter = 'all';
  const years = [...new Set(photos.map(yearOf))].sort().reverse();
  if (!years.includes(state.year)) state.year = '';
  const filters = mine.length > 0 && mine.length < photos.length;
  $('tabs').hidden = !filters && years.length < 2;
  for (const tab of $('tabs').querySelectorAll('button')) {
    tab.hidden = !filters && tab.dataset.filter === 'mine';
    tab.setAttribute('aria-pressed', String(tab.dataset.filter === state.filter));
  }
  $('yearLabel').hidden = years.length < 2;
  $('year').replaceChildren(new Option('Alle Jahre', ''), ...years.map((year) => new Option(year, year)));
  $('year').value = state.year;

  const chosen = (state.filter === 'mine' ? mine : photos).filter((photo) => !state.year || yearOf(photo) === state.year);
  const groups = groupPhotos(chosen);
  for (const { by, photos: all, parts } of groups) {
    if (by) parts.push(...byCaption(all).map((run) => ({ rows: rows(run), caption: run[0].caption })));
  }
  state.shown = groups.flatMap(({ by, photos: all, parts }) => (by ? parts.flatMap((part) => part.rows.flat()) : all));
  state.waiting = groups;
  const before = keepPlace ? $('posts').children.length : 0;
  nearby.disconnect();
  $('posts').replaceChildren();
  do addPosts(); while (state.waiting.length && $('posts').children.length < before);
  $('empty').textContent = chosen.length ? ''
    : canView ? 'Noch ist kein Foto auf dem Bilderrahmen. Schick das erste!'
      : 'Die Fotos auf dem Bilderrahmen sind noch nicht freigegeben. Schicken kannst du trotzdem.';
}

function postOf({ by, photos, parts }) {
  const post = element('section', 'post');
  const heading = element('header');
  if (!by) {
    heading.append(element('h2', '', month(photos[0].uploadDate)));
    const grid = element('div', 'month');
    grid.append(...photos.map(photoButton));
    post.append(heading, grid);
    return post;
  }
  heading.append(element('h2', '', from(photos[0])), element('span', '', day(photos[0].uploadDate)));
  post.append(heading);
  for (const part of parts) {
    const node = element('div', 'part');
    for (const photosInRow of part.rows) {
      const row = element('div', photosInRow.length === 1 ? 'row single' : 'row');
      row.append(...photosInRow.map(photoButton));
      node.append(row);
    }
    if (part.caption) node.append(element('p', '', part.caption));
    post.append(node);
  }
  return post;
}

// There can be thousands of photos, so they go on the page while scrolling.
function addPosts() {
  let added = 0;
  while (state.waiting.length && added < 60) {
    const group = state.waiting.shift();
    added += group.photos.length;
    $('posts').append(postOf(group));
  }
  moreNeeded.unobserve($('more')); // Observing again reports it if it is still near.
  if (state.waiting.length) moreNeeded.observe($('more'));
}
const moreNeeded = new IntersectionObserver(([{ isIntersecting }]) => {
  if (isIntersecting) addPosts();
}, { rootMargin: '1500px 0px' });

$('year').addEventListener('change', () => {
  state.year = $('year').value;
  announce();
  showGallery();
});

$('tabs').addEventListener('click', ({ target }) => {
  if (!target.dataset.filter) return;
  state.filter = target.dataset.filter;
  announce();
  showGallery();
});

// ---------- One photo ----------

function openPhoto(photo) {
  announce();
  history.pushState(null, '');
  $('photoView').showModal();
  showPhoto(photo);
}

function closeOpened() {
  if (state.open?.url) URL.revokeObjectURL(state.open.url);
  state.open = null;
}

async function showPhoto(photo) {
  closeOpened();
  const opened = state.open = { photo };
  const index = state.shown.indexOf(photo);
  $('previous').disabled = index <= 0;
  $('next').disabled = index === state.shown.length - 1;
  $('photo').src = `/api/photos/${photo.id}?klein`;
  $('photo').alt = photo.caption || 'Foto auf dem Bilderrahmen';
  $('photoBy').textContent = [photo.by && from(photo), photo.uploadDate > 0 && day(photo.uploadDate)].filter(Boolean).join(' · ');
  $('photoCaption').textContent = photo.caption;
  $('delete').hidden = !(photo.mine && state.gallery.canDelete);
  $('save').disabled = true;
  $('photoStatus').textContent = '';
  try {
    const blob = await api(`photos/${photo.id}`);
    if (state.open !== opened) return;
    opened.blob = blob;
    opened.url = URL.createObjectURL(blob);
    const big = new Image();
    big.src = opened.url;
    // A photo this browser cannot show can still be saved.
    const fits = await big.decode().then(() => true, () => false);
    if (state.open !== opened) return;
    if (fits) $('photo').src = opened.url;
    $('save').disabled = false;
  } catch (error) {
    if (state.open === opened) $('photoStatus').textContent = error.message;
  }
}

function step(by) {
  const photo = state.shown[state.shown.indexOf(state.open?.photo) + by];
  if (photo && !state.busy) showPhoto(photo);
}
$('previous').addEventListener('click', () => step(-1));
$('next').addEventListener('click', () => step(1));
$('photoView').addEventListener('keydown', ({ key }) => {
  if (key === 'ArrowLeft') step(-1);
  if (key === 'ArrowRight') step(1);
});
let touch = null;
$('stage').addEventListener('touchstart', ({ touches }) => {
  // Two fingers, or a page that is zoomed in: that is not a swipe.
  touch = touches.length === 1 && (visualViewport?.scale ?? 1) < 1.05 ? touches[0] : null;
}, { passive: true });
$('stage').addEventListener('touchend', ({ changedTouches: [end] }) => {
  if (!touch) return;
  const x = end.clientX - touch.clientX;
  if (Math.abs(x) > 50 && Math.abs(x) > 2 * Math.abs(end.clientY - touch.clientY)) step(x < 0 ? 1 : -1);
  touch = null;
});

$('photoBack').addEventListener('click', goBack);
$('photoView').addEventListener('cancel', (event) => {
  event.preventDefault();
  if (!state.busy) goBack();
});
$('photoView').addEventListener('close', () => {
  closeOpened();
  $('photo').removeAttribute('src');
});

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
  if (!await ask('Dieses Foto löschen?', 'Es verschwindet vom Bilderrahmen. In der Sicherungskopie der Fotos bleibt es erhalten.', 'Behalten', 'Löschen', true)) return;
  if (state.open?.photo !== photo) return;
  state.busy = 'delete';
  $('delete').disabled = true;
  $('photoStatus').textContent = 'Foto wird gelöscht …';
  let failed = '';
  try {
    await api(`photos/${photo.id}`, { method: 'DELETE' });
  } catch (error) {
    failed = error.message;
  }
  state.busy = '';
  $('delete').disabled = false;
  $('photoStatus').textContent = failed;
  if (failed) return;
  if (state.gallery) {
    state.gallery.photos = state.gallery.photos.filter(({ id }) => id !== photo.id);
    showGallery(true);
  }
  goBack();
  announce('Foto gelöscht.');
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
  announce();
  let failed = 0;
  let left = 0;
  for (const [index, file] of files.entries()) {
    if (state.chosen.length === maxPhotos) {
      left = files.length - index;
      break;
    }
    const waiting = files.length === 1 ? 'Foto wird vorbereitet …' : `Foto ${index + 1} von ${files.length} wird vorbereitet …`;
    update(waiting);
    try {
      const jpeg = await toJPEG(file);
      state.chosen.push({ jpeg, date: await dateTaken(file), url: URL.createObjectURL(jpeg), state: '', caption: null });
    } catch {
      failed++;
    }
  }
  state.busy = '';
  const notes = [];
  if (failed) notes.push(`${failed === 1 ? 'Eine Datei ließ' : `${failed} Dateien ließen`} sich nicht als Foto öffnen.`);
  if (left) notes.push(`Mehr als ${maxPhotos} Fotos auf einmal gehen nicht. Schick die übrigen bitte danach.`);
  if (state.view !== 'draft' && state.chosen.length) open('draft');
  if (state.view === 'draft') draftText(notes.join(' '), true);
  else announce(notes.join(' '));
  update();
}

function draftText(text = '', isError = false) {
  say('draftText', text);
  $('draftText').classList.toggle('error', isError);
}

function removeChosen(entry) {
  state.chosen = state.chosen.filter((other) => other !== entry);
  URL.revokeObjectURL(entry.url);
  const [last, more] = state.chosen;
  if (last && !more && last.caption !== null) { // The one field left is for this photo.
    $('caption').value = last.caption;
    last.caption = null;
  }
}

function clearDraft() {
  state.chosen.forEach(removeChosen);
  $('caption').value = '';
  document.querySelector('[name=fit][value=true]').checked = true;
  draftText();
}

// A photo's own text, or the one for all.
const captionOf = (entry) => entry.caption ?? $('caption').value.trim();

function showCaptions() {
  $('chosen').querySelectorAll('.own').forEach((node, index) => {
    const { caption } = state.chosen[index];
    node.textContent = caption || (caption === '' ? 'Ohne Text' : $('caption').value.trim() ? 'Text ändern' : 'Eigener Text');
    node.classList.toggle('set', caption !== null);
    node.setAttribute('aria-label', `Foto ${index + 1}: ${caption ? `${caption}. Text ändern` : node.textContent}`);
  });
}
$('caption').addEventListener('input', showCaptions);

function editCaption(entry) {
  const dialog = $('ownCaption');
  $('ownPhoto').src = entry.url;
  $('ownText').value = captionOf(entry);
  $('ownReset').hidden = entry.caption === null;
  dialog.returnValue = '';
  dialog.showModal();
  dialog.addEventListener('close', () => {
    const text = $('ownText').value.trim();
    if (dialog.returnValue === 'reset') entry.caption = null;
    if (dialog.returnValue === 'save') entry.caption = text === $('caption').value.trim() ? null : text;
    showCaptions();
  }, { once: true });
}

const pending = () => state.chosen.filter((entry) => !entry.state);
const unclear = () => state.chosen.filter((entry) => entry.state === 'unclear');

function showChosen() {
  const started = state.busy === 'send' || state.chosen.some((entry) => entry.state);
  const frames = $('chosen');
  frames.classList.toggle('one', state.chosen.length === 1);
  frames.classList.toggle('fill', document.querySelector('[name=fit]:checked').value === 'false');
  frames.replaceChildren(...state.chosen.map((entry, index) => {
    const pick = element('div', 'pick');
    const frame = element('div', 'frame');
    const image = element('img');
    image.src = entry.url;
    image.alt = `Foto ${index + 1}`;
    frame.append(image);
    if (entry.state) {
      const mark = element('span', 'mark', entry.state === 'sent' ? 'Angekommen' : 'Unklar');
      if (entry.state === 'sent') mark.prepend(icon('check'));
      frame.append(mark);
    }
    if (!state.busy && entry.state !== 'sent') {
      const remove = button('remove', '', () => {
        removeChosen(entry);
        if (state.chosen.some((other) => other.state !== 'sent')) update();
        else finish();
      });
      remove.setAttribute('aria-label', `Foto ${index + 1} weglassen`);
      remove.append(icon('close'));
      frame.append(remove);
    }
    pick.append(frame);
    if (!started && state.chosen.length > 1) {
      const own = button('own', '', () => editCaption(entry));
      own.disabled = Boolean(state.busy);
      pick.append(own);
    }
    return pick;
  }));
  showCaptions();
  if (!started && state.chosen.length < maxPhotos) {
    const more = button('more', '', () => $('files').click());
    more.append(icon('plus'), 'Weitere Fotos');
    more.disabled = Boolean(state.busy);
    frames.append(more);
  }
}

// Brings the draft and the button at the bottom in line with the state.
function update(waiting = '') {
  const person = me();
  const total = state.chosen.length;
  const left = pending().length;
  const sending = state.busy === 'send';
  const started = sending || state.chosen.some((entry) => entry.state);
  const main = $('main');
  $('who').firstElementChild.textContent = person?.name || '';
  $('who').setAttribute('aria-label', `Du bist ${person?.name}. Name ändern`);
  $('who').disabled = Boolean(state.busy);
  $('actions').hidden = state.view === 'names' || sending;
  main.disabled = Boolean(state.busy) || !person?.paired;
  main.classList.remove('look');

  let reason = waiting;
  if (person && !person.paired) {
    reason = `${person.name} ist noch nicht mit dem Bilderrahmen verbunden. Sag bitte ${state.people.find((p) => p.viewer).name} Bescheid.`;
  }
  if (state.view === 'gallery') {
    main.textContent = total ? 'Weiter' : 'Fotos schicken';
    if (total && !waiting) reason = `${count(total)} ${total === 1 ? 'wartet' : 'warten'} noch.`;
  }
  say('reason', reason);
  if (state.view !== 'draft') return;

  $('cancel').hidden = Boolean(state.busy);
  $('form').hidden = $('greeting').hidden = started;
  $('sender').textContent = person.name;
  $('captionLabel').textContent = total > 1 ? 'Gruß für alle Fotos' : 'Gruß dazu';
  $('captionHelp').textContent = total > 1 ? 'Kann leer bleiben. Unter jedem Foto kannst du den Text einzeln ändern.' : 'Kann leer bleiben.';
  $('caption').disabled = $('changeSender').disabled = Boolean(state.busy);
  if (!sending) {
    $('draftTitle').textContent = total === 1 ? 'Dein Foto' : `Deine ${total} Fotos`;
    if (unclear().length) {
      main.textContent = 'Auf dem Bilderrahmen nachsehen';
      main.classList.add('look');
    } else {
      main.textContent = !started ? `${count(left)} schicken` : left === 1 ? 'Das letzte Foto schicken' : `Die übrigen ${left} schicken`;
    }
  }
  showChosen();
}

$('files').addEventListener('change', ({ currentTarget }) => {
  const files = [...currentTarget.files];
  currentTarget.value = '';
  addFiles(files);
});
for (const radio of document.querySelectorAll('[name=fit]')) radio.addEventListener('change', () => update());
$('cancel').addEventListener('click', goBack);
$('main').addEventListener('click', () => {
  if (state.view === 'gallery') {
    if (state.chosen.length) resume();
    else $('files').click();
  } else if (unclear().length) lookForUnclear();
  else send();
});

// ---------- Sending ----------

async function send() {
  if (state.busy || !pending().length) return;
  state.busy = 'send';
  const total = state.chosen.length;
  const position = () => state.chosen.filter((entry) => entry.state).length + 1;
  let problem = '';
  draftText('Bitte lass die Seite so lange offen.');
  scrollTo(0, 0);
  for (const entry of pending()) {
    $('draftTitle').textContent = total === 1 ? 'Dein Foto wird geschickt …' : `Foto ${position()} von ${total} wird geschickt …`;
    update();
    const body = new FormData();
    body.append('caption', captionOf(entry));
    body.append('fit', document.querySelector('[name=fit]:checked').value);
    if (entry.date) body.append('photoDate', String(entry.date));
    body.append('photo', entry.jpeg, 'photo.jpg');
    try {
      await api('photos', { method: 'POST', body });
      entry.state = 'sent';
    } catch (error) {
      // The frame's own list may settle whether an unconfirmed photo arrived.
      if (error.unconfirmed && await isOnFrame(error.unconfirmed)) {
        entry.state = 'sent';
        continue;
      }
      if (error.unconfirmed) entry.state = 'unclear';
      problem = error.message;
      break;
    }
  }
  state.busy = '';
  if (!problem) {
    finish();
    return;
  }
  const sent = state.chosen.filter((entry) => entry.state === 'sent').length;
  draftText(`${sent ? `${sent} von ${total} Fotos ${sent === 1 ? 'ist' : 'sind'} angekommen. ` : ''}${problem}`, true);
  update();
}

async function isOnFrame(id) {
  try {
    return (await api('photos')).photos.some((photo) => photo.id === id);
  } catch {
    return false;
  }
}

function finish() {
  const sent = state.chosen.filter((entry) => entry.state === 'sent').length;
  discard = true;
  goBack();
  if (!sent) return;
  announce(sent === 1 ? 'Dein Foto ist auf dem Bilderrahmen.' : `Deine ${sent} Fotos sind auf dem Bilderrahmen.`, icon('check'));
  loadGallery();
}

// Shows the gallery and keeps the draft, so that nobody sends a photo twice.
function lookForUnclear() {
  park = true;
  goBack();
  loadGallery();
}

async function resume() {
  open('draft');
  if (!unclear().length) return;
  const again = await ask('War das Foto auf dem Bilderrahmen zu sehen?', 'Wenn nicht, kannst du es noch einmal schicken.', 'Ja, es ist da', 'Nein, noch einmal');
  for (const entry of unclear()) entry.state = again ? '' : 'sent';
  draftText();
  if (pending().length) update();
  else finish();
}
addEventListener('beforeunload', (event) => { if (state.busy === 'send') event.preventDefault(); });

// ---------- Start ----------

async function start() {
  try {
    Object.assign(state, await api('status'));
  } catch (error) {
    $('gallery').hidden = false;
    $('who').hidden = true;
    $('empty').replaceChildren(element('p', '', error.message), button('text', 'Noch einmal versuchen', () => location.reload()));
    return;
  }
  if (!state.person) {
    showNames();
    return;
  }
  show('gallery');
  loadGallery();
}
start();
