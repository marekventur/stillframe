'use strict';

const byId = (id) => document.getElementById(id);
const maxPhotos = 30;
const maxPhotoSide = 2560;
const pageSize = 20;
const state = {
  composing: false, draftPhoto: null, frames: [], frame: '', photos: [], selecting: false, sending: false,
  pairing: false, gallery: null, galleryBusy: false, shown: 0, previews: new Map(),
  galleryRequest: null, openedPhoto: null, photoBusy: false,
};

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

function button(label, action, style = 'secondary', symbol) {
  const node = element('button', `button ${style}`);
  node.type = 'button';
  if (symbol) node.append(icon(symbol));
  node.append(label);
  node.addEventListener('click', action);
  return node;
}

function status(id, text = '', error = false) {
  const node = byId(id);
  node.textContent = text;
  node.classList.toggle('error', error);
  node.hidden = !text;
}

async function api(path, { method = 'GET', body, binary = false, signal } = {}) {
  const headers = { 'X-Stillframe': 'web' };
  if (body && !(body instanceof FormData)) {
    headers['Content-Type'] = 'application/json';
    body = JSON.stringify(body);
  }
  let response;
  try {
    response = await fetch(`/api/${path}`, { method, headers, body, signal, cache: 'no-store' });
  } catch (error) {
    if (error.name === 'AbortError') throw error;
    throw new Error('The Stillframe server could not be reached. Check that it is running and try again.');
  }
  if (binary && response.ok) {
    return { blob: await response.blob(), disposition: response.headers.get('Content-Disposition') };
  }
  const data = await response.json().catch(() => undefined);
  if (!response.ok || data === undefined) {
    throw new Error(data?.error || 'The Stillframe server could not complete the request.');
  }
  return data;
}

function frameQuery(frame = state.frame, extra = {}) {
  return new URLSearchParams({ frame, ...extra }).toString();
}

function saved(key, value) {
  try {
    if (value === undefined) return localStorage.getItem(key) || '';
    localStorage.setItem(key, value);
  } catch {
    // The app still works if this browser disables local storage.
    return '';
  }
}

function emptyView(container, symbol, title, copy, action) {
  const marker = element('span', 'state-icon');
  marker.append(icon(symbol));
  container.replaceChildren(marker, element('h2', '', title), element('p', '', copy));
  if (action) container.append(action);
}

function updateFrames() {
  const paired = Boolean(state.frame);
  byId('current-frame').textContent = state.frame || 'Pair a frame';
  byId('choose-frame').setAttribute('aria-label', paired ? `Choose frame. Selected: ${state.frame}` : 'Pair a frame');
  byId('refresh-gallery').hidden = !paired;
  byId('refresh-gallery').disabled = !paired || state.galleryBusy || state.sending;

  const list = byId('frames-list');
  list.classList.toggle('empty-view', !state.frames.length);
  if (!state.frames.length) {
    emptyView(list, 'frame', 'No paired frames', 'Add a Frameo frame using the friend code shown on the device.');
    return;
  }
  list.replaceChildren(...state.frames.map((frame) => {
    const row = element('div', 'frame-row');
    const marker = element('span', 'state-icon');
    marker.append(icon('frame'));
    const selected = frame === state.frame;
    const choose = selected ? element('span', 'frame-state') : button('Select frame', () => {
      setFrame(frame);
      byId('frames-dialog').close();
    });
    if (selected) {
      choose.append(icon('check'), 'Selected');
      choose.tabIndex = -1;
    } else {
      choose.disabled = state.sending;
      choose.setAttribute('aria-label', `Select ${frame}`);
    }
    const forget = button('Forget', () => forgetFrame(frame), 'destructive-outline');
    forget.disabled = state.sending;
    forget.setAttribute('aria-label', `Forget ${frame}`);
    row.append(marker, element('h2', '', frame), choose, forget);
    return row;
  }));
}

function setFrame(frame) {
  state.frame = frame;
  saved('stillframe-frame', frame);
  updateFrames();
  updateSendControls();
  if (!state.composing) loadGallery();
}

async function refreshFrames(preferred = state.frame) {
  state.frames = await api('frames');
  setFrame(state.frames.includes(preferred) ? preferred : (state.frames[0] || ''));
}

function openFramePicker() {
  if (state.sending) return;
  if (state.frames.length) byId('frames-dialog').showModal();
  else openPair();
}

function openPair() {
  if (state.sending || state.pairing) return;
  status('pair-status');
  const form = byId('pair-form');
  form.elements.sender.value ||= saved('stillframe-sender');
  byId('pair-dialog').showModal();
}

byId('pair-form').addEventListener('submit', async (event) => {
  event.preventDefault();
  const form = event.currentTarget;
  const code = form.elements.code.value.replace(/[\s-]/g, '');
  const name = form.elements.name.value.trim();
  const sender = form.elements.sender.value.trim();
  if (!/^[0-9]{7,31}$/.test(code) || !name || !sender) {
    status('pair-status', 'Enter the digits shown on the frame and fill in both names.', true);
    return;
  }
  state.pairing = true;
  for (const control of form.elements) control.disabled = true;
  status('pair-status', 'Connecting to your frame…');
  try {
    await api('frames', { method: 'POST', body: { code, name, sender } });
    saved('stillframe-sender', sender);
    await refreshFrames(name);
    byId('pair-dialog').close();
    form.reset();
    status('send-status', `${name} is paired.`);
  } catch (error) {
    status('pair-status', error.message, true);
  } finally {
    state.pairing = false;
    for (const control of form.elements) control.disabled = false;
  }
});

function confirmAction(title, message, label) {
  const dialog = byId('confirm-dialog');
  byId('confirm-title').textContent = title;
  byId('confirm-message').textContent = message;
  byId('confirm-action').textContent = label;
  dialog.returnValue = 'cancel';
  dialog.showModal();
  return new Promise((resolve) => {
    dialog.addEventListener('close', () => resolve(dialog.returnValue === 'confirm'), { once: true });
  });
}

async function accountEmail() {
  try {
    const response = await fetch('/cdn-cgi/access/get-identity', {
      cache: 'no-store', credentials: 'same-origin', redirect: 'error', signal: AbortSignal.timeout(5000),
    });
    if (!response.ok) return '';
    const identity = await response.json();
    return typeof identity?.email === 'string' ? identity.email.trim() : '';
  } catch {
    return '';
  }
}

window.addEventListener('pageshow', async () => {
  if (location.protocol !== 'https:' || typeof byId('account-menu').hidePopover !== 'function') return;
  const trigger = byId('account-menu-trigger');
  trigger.hidden = true;
  const email = await accountEmail();
  byId('account-email').textContent = email;
  trigger.hidden = !email;
});

byId('sign-out').addEventListener('click', async (event) => {
  const control = event.currentTarget;
  control.disabled = true;
  status('account-status');
  try {
    const email = await accountEmail();
    if (!email) {
      status('account-status', 'Could not verify your account. Try again.', true);
      return;
    }
    byId('account-email').textContent = email;
    byId('account-menu').hidePopover();
    if (await confirmAction('Sign out?', `Sign out ${email} from Cloudflare Access? This also ends your sessions in other apps on the same Access account.`, 'Sign out')) {
      location.assign('/cdn-cgi/access/logout');
    } else {
      byId('account-menu-trigger').focus();
    }
  } finally {
    control.disabled = false;
  }
});

async function forgetFrame(frame) {
  if (!await confirmAction('Forget this frame?', `You’ll need a new friend code to pair ${frame} again.`, 'Forget frame')) return;
  try {
    await api(`frames?${frameQuery(frame)}`, { method: 'DELETE' });
    await refreshFrames();
  } catch (error) {
    const notice = element('p', 'notice error', error.message);
    notice.setAttribute('role', 'status');
    byId('frames-list').prepend(notice);
  }
}

function updateSendControls() {
  const count = state.photos.length;
  const busy = state.sending || state.selecting;
  const quantity = `${count} ${count === 1 ? 'photo' : 'photos'}`;
  const homeAction = byId('choose-files');
  homeAction.hidden = state.composing;
  homeAction.disabled = busy;
  homeAction.querySelector('span').textContent = count ? `Review ${quantity}` : 'Add photos';
  homeAction.querySelector('use').setAttribute('href', count ? '#i-image' : '#i-plus');
  byId('draft-title').textContent = count ? `${quantity} selected` : 'Send photos';
  byId('caption-label').textContent = count > 1 ? 'Caption for all photos' : 'Caption';
  byId('back-to-gallery').hidden = !state.composing;
  byId('back-to-gallery').disabled = state.sending;
  byId('choose-frame').disabled = state.sending;
  byId('remove-photo').disabled = busy || !count;
  byId('add-files').disabled = busy || count >= maxPhotos;
  byId('caption').disabled = state.sending;
  byId('fit').disabled = state.sending;
  status('send-summary', state.composing && count ? (state.frame ? `To ${state.frame}` : 'Choose a frame to send') : '');
  const send = byId('send-photos');
  send.hidden = !state.composing;
  send.disabled = busy || !count;
  send.querySelector('span').textContent = state.sending
    ? 'Sending…' : !count ? 'Send photos' : !state.frame ? 'Pair a frame' : count === 1 ? 'Send photo' : `Send ${count} photos`;
  send.querySelector('use').setAttribute('href', count && !state.frame ? '#i-link' : '#i-send');
  document.querySelectorAll('[data-pair]').forEach((control) => { control.disabled = state.sending; });
}

function renderPhotos() {
  if (!state.photos.includes(state.draftPhoto)) state.draftPhoto = state.photos[0] || null;
  const strip = byId('selected-photos');
  strip.hidden = state.photos.length < 2;
  strip.replaceChildren(...state.photos.map((entry, index) => {
    const preview = thumbnail(`Select photo ${index + 1}: ${entry.file.name}`, () => {
      state.draftPhoto = entry;
      updateDraftPreview();
    });
    preview.append(photoImage(entry.url));
    return preview;
  }));
  updateDraftPreview();
  updateSendControls();
}

function removePhoto(entry) {
  state.photos = state.photos.filter((item) => item !== entry);
  URL.revokeObjectURL(entry.url);
}

function updateDraftPreview() {
  const image = byId('draft-image');
  const preview = byId('draft-preview');
  const selected = state.draftPhoto;
  if (!selected) {
    image.removeAttribute('src');
    return;
  }
  if (image.getAttribute('src') !== selected.url) image.src = selected.url;
  preview.setAttribute('aria-label', `Open preview of ${selected.file.name}`);
  preview.classList.toggle('crop', !byId('fit').checked);
  Array.from(byId('selected-photos').children).forEach((tile, index) => {
    tile.setAttribute('aria-pressed', String(state.photos[index] === selected));
  });
}

function updateCaptionCount() {
  const caption = byId('caption');
  byId('caption-count').textContent = `${caption.value.length} / ${caption.maxLength}`;
}

async function isHEIC(file) {
  const type = new TextDecoder('latin1').decode(await file.slice(4, 12).arrayBuffer());
  return /^ftyp(hei[cxms]|hev[cxms]|mif1|msf1)$/.test(type);
}

// One worker at a time; it is ended after each photo, which frees its memory.
function convertHEIC(file) {
  return new Promise((resolve, reject) => {
    const worker = new Worker('heic-worker.js');
    const finish = (jpeg) => {
      worker.terminate();
      if (jpeg) resolve(jpeg);
      else reject(new Error('Could not convert this photo.'));
    };
    worker.addEventListener('message', ({ data }) => finish(data));
    worker.addEventListener('error', () => finish(null));
    worker.postMessage({ file, maxSide: maxPhotoSide });
  });
}

// Returns the photo with a URL the browser can show. "file" stays the original,
// which holds the capture date. Safari opens HEIC itself; others need a copy.
async function openPhoto(file) {
  let url = URL.createObjectURL(file);
  try {
    await photoImage(url).decode();
    return { file, url };
  } catch (error) {
    URL.revokeObjectURL(url);
    if (!await isHEIC(file)) throw error;
  }
  const jpeg = await convertHEIC(file);
  url = URL.createObjectURL(jpeg);
  try {
    await photoImage(url).decode();
    return { file, url, jpeg };
  } catch (error) {
    URL.revokeObjectURL(url);
    throw error;
  }
}

async function addFiles(files) {
  if (state.selecting || state.sending || !files.length) return;
  state.selecting = true;
  updateSendControls();
  status('send-status', 'Opening photos…');
  let skipped = 0;
  let limited = false;
  for (const file of files) {
    if (state.photos.length === maxPhotos) {
      limited = true;
      break;
    }
    if (file.type && !file.type.startsWith('image/')) {
      skipped++;
      continue;
    }
    try {
      state.photos.push(await openPhoto(file));
    } catch {
      skipped++;
    }
  }
  state.selecting = false;
  renderPhotos();
  if (state.photos.length) setComposing(true);
  const notes = [];
  if (skipped) notes.push(`${skipped === 1 ? 'One file' : `${skipped} files`} could not be opened as ${skipped === 1 ? 'a photo' : 'photos'}.`);
  if (limited) notes.push(`You can send up to ${maxPhotos} photos at a time.`);
  if (notes.length) status('send-status', notes.join(' '), Boolean(skipped));
  else status('send-status');
}

async function prepareJPEG(entry) {
  if (entry.jpeg) return entry.jpeg;
  const image = photoImage(entry.url);
  await image.decode();
  const ratio = Math.min(1, maxPhotoSide / Math.max(image.naturalWidth, image.naturalHeight));
  const canvas = document.createElement('canvas');
  canvas.width = Math.max(1, Math.round(image.naturalWidth * ratio));
  canvas.height = Math.max(1, Math.round(image.naturalHeight * ratio));
  const context = canvas.getContext('2d', { alpha: false });
  if (!context) throw new Error('Your browser could not prepare this photo.');
  context.fillStyle = '#fff';
  context.fillRect(0, 0, canvas.width, canvas.height);
  context.drawImage(image, 0, 0, canvas.width, canvas.height);
  return new Promise((resolve, reject) => {
    canvas.toBlob((blob) => {
      if (blob) resolve(blob);
      else reject(new Error('Your browser could not convert this photo to JPEG.'));
    }, 'image/jpeg', 0.9);
  });
}

async function readCaptureDate(file) {
  try {
    const { exif } = await globalThis.ExifReader.load(file, {
      expanded: true,
      includeTags: { exif: ['DateTimeOriginal', 'OffsetTimeOriginal'] },
    });
    const original = exif?.DateTimeOriginal?.value?.[0];
    const parts = /^([0-9]{4}):([0-9]{2}):([0-9]{2}) ([0-9]{2}:[0-9]{2}:[0-9]{2})$/.exec(original?.trim());
    if (!parts) return 0;
    const [, year, month, day, time] = parts;
    const iso = `${year}-${month}-${day}T${time}`;
    const utc = Date.parse(`${iso}Z`);
    if (!Number.isFinite(utc) || new Date(utc).toISOString().slice(0, 19) !== iso) return 0;

    const offset = exif.OffsetTimeOriginal?.value?.[0]?.trim() || '';
    const zone = /^[+-](?:(?:0\d|1[0-3]):[0-5]\d|14:00)$/.test(offset) ? offset : '';
    const timestamp = Date.parse(`${iso}${zone}`);
    return Number.isFinite(timestamp) && timestamp > 0 ? timestamp : 0;
  } catch {
    return 0;
  }
}

async function sendPhotos() {
  if (state.sending || !state.photos.length) return;
  if (!state.frame) {
    openPair();
    return;
  }
  const frame = state.frame;
  const batch = [...state.photos];
  const caption = byId('caption').value.trim();
  const fit = String(byId('fit').checked);
  state.sending = true;
  updateSendControls();
  updateFrames();
  let sent = 0;
  try {
    for (const entry of batch) {
      status('send-status', `Sending photo ${sent + 1} of ${batch.length} to ${frame}…`);
      const captureDate = await readCaptureDate(entry.file);
      const jpeg = await prepareJPEG(entry);
      const body = new FormData();
      body.append('frame', frame);
      body.append('caption', caption);
      body.append('fit', fit);
      if (captureDate) body.append('photoDate', String(captureDate));
      body.append('photo', jpeg, 'photo.jpg');
      await api('send', { method: 'POST', body });
      sent++;
      if (state.openedPhoto === entry) byId('photo-dialog').close();
      removePhoto(entry);
      renderPhotos();
    }
    byId('caption').value = '';
    updateCaptionCount();
    status('send-status', `${sent} ${sent === 1 ? 'photo' : 'photos'} sent to ${frame}.`);
  } catch (error) {
    status('send-status', `${sent ? `${sent} of ${batch.length} confirmed. ` : ''}${error.message}`, true);
  } finally {
    state.sending = false;
    updateSendControls();
    updateFrames();
    if (!state.photos.length) setComposing(false);
  }
}

function thumbnail(label, action) {
  const node = element('button', 'thumbnail');
  node.setAttribute('aria-label', label);
  node.type = 'button';
  node.append(icon('image'));
  node.addEventListener('click', action);
  return node;
}

function photoImage(url) {
  const image = element('img');
  image.alt = '';
  image.decoding = 'async';
  if (url) image.src = url;
  return image;
}

function clearGallery() {
  state.galleryRequest?.abort();
  state.galleryRequest = null;
  state.galleryBusy = false;
  if (state.openedPhoto?.id && byId('photo-dialog').open) byId('photo-dialog').close();
  for (const preview of state.previews.values()) {
    if (preview.url) URL.revokeObjectURL(preview.url);
  }
  state.previews.clear();
  previewObserver.disconnect();
  byId('gallery-sorting').hidden = true;
  byId('gallery-photos').replaceChildren();
  state.gallery = null;
  state.shown = 0;
}

async function loadGallery() {
  clearGallery();
  status('gallery-status');
  const area = byId('gallery-empty');
  area.hidden = false;
  byId('gallery-photos').hidden = true;
  byId('load-more').hidden = true;
  if (!state.frame || state.sending) {
    if (state.sending) emptyView(area, 'send', 'Photos are sending', 'The gallery will load when the batch finishes.');
    else emptyView(area, 'frame', 'Pair a frame to see its photos', 'Photos appear here after you pair a frame and its owner approves photo access.',
      button('Pair a frame', openPair, 'primary', 'plus'));
    updateFrames();
    return;
  }
  const controller = new AbortController();
  state.galleryRequest = controller;
  state.galleryBusy = true;
  updateFrames();
  emptyView(area, 'image', 'Loading gallery…', `Checking photo access on ${state.frame}.`);
  try {
    const gallery = await api(`gallery?${frameQuery()}`, { signal: controller.signal });
    if (!controller.signal.aborted) {
      state.gallery = gallery;
      renderGallery();
    }
  } catch (error) {
    if (!controller.signal.aborted) emptyView(area, 'image', 'Gallery unavailable', error.message,
      button('Try again', loadGallery, 'secondary', 'refresh'));
  } finally {
    if (!controller.signal.aborted) {
      state.galleryBusy = false;
      updateFrames();
    }
  }
}

function renderGallery() {
  const gallery = state.gallery;
  const area = byId('gallery-empty');
  if (!gallery.canView) {
    emptyView(area, 'lock', 'Photo access is required', 'Ask the frame owner to approve photo access on the frame.',
      button('Request photo access', () => requestAccess(false), 'primary', 'lock'));
    return;
  }
  if (!gallery.canManage) {
    const message = byId('gallery-status');
    status('gallery-status', 'You can view and download photos. ');
    message.append(button('Request management access', () => requestAccess(true), 'secondary'));
  }
  if (!gallery.photos.length) {
    emptyView(area, 'image', 'No photos on this frame', 'Use Add photos to send the first batch.');
    return;
  }
  area.hidden = true;
  byId('gallery-sorting').hidden = false;
  byId('gallery-photos').hidden = false;
  sortGallery();
}

async function requestAccess(manage) {
  if (state.galleryBusy) return;
  const controller = state.galleryRequest;
  state.galleryBusy = true;
  updateFrames();
  status('gallery-status', 'Waiting for the owner to approve the request on the frame…');
  byId('gallery-empty').querySelectorAll('button').forEach((control) => { control.disabled = true; });
  try {
    await api(`gallery/access?${frameQuery()}`, { method: 'POST', body: { manage }, signal: controller.signal });
    if (!controller.signal.aborted) await loadGallery();
  } catch (error) {
    if (controller.signal.aborted) return;
    state.galleryBusy = false;
    updateFrames();
    status('gallery-status', error.message, true);
    byId('gallery-status').append(' ', button('Try again', () => requestAccess(manage), 'secondary'));
    byId('gallery-empty').querySelectorAll('button').forEach((control) => { control.disabled = false; });
  }
}

const gallerySort = byId('gallery-sort');
gallerySort.value = saved('stillframe-gallery-sort') === 'uploadDate' ? 'uploadDate' : 'photoDate';
const galleryOrder = byId('gallery-order');
galleryOrder.value = saved('stillframe-gallery-order') === 'oldest' ? 'oldest' : 'newest';

function photoDateNotice(photo) {
  if (!(photo.photoDate > 0)) return 'No date taken';
  // Older uploads and some frames use transfer time as a capture date.
  if (photo.uploadDate > 0 && Math.abs(photo.photoDate - photo.uploadDate) <= 60_000) return 'Date taken unverified';
  return '';
}

function galleryTimestamp(photo) {
  if (gallerySort.value === 'photoDate') return photoDateNotice(photo) ? 0 : photo.photoDate;
  return Math.max(0, photo.uploadDate || 0);
}

function photoLabel(photo) {
  const uploaded = gallerySort.value === 'uploadDate';
  const timestamp = galleryTimestamp(photo);
  if (!timestamp) return uploaded ? 'Upload date unavailable' : photoDateNotice(photo);
  return `${uploaded ? 'Uploaded' : 'Taken'} ${new Date(timestamp).toLocaleDateString()}`;
}

function sortGallery() {
  if (!state.gallery?.photos.length) return;
  const direction = galleryOrder.value === 'oldest' ? 1 : -1;
  state.gallery.photos.sort((a, b) => {
    const first = galleryTimestamp(a);
    const second = galleryTimestamp(b);
    const missingLast = Number(!first) - Number(!second);
    return missingLast || direction * (first - second || a.date - b.date);
  });
  previewObserver.disconnect();
  byId('gallery-photos').replaceChildren();
  state.shown = 0;
  addGalleryPage();
}

function previewURL(id) {
  if (state.previews.has(id)) return state.previews.get(id).pending;
  const { signal } = state.galleryRequest;
  const preview = {};
  preview.pending = api(`gallery/photo?${frameQuery(state.frame, { id, preview: true })}`, { binary: true, signal })
    .then(({ blob }) => {
      if (signal.aborted) throw new DOMException('Gallery closed', 'AbortError');
      preview.url = URL.createObjectURL(blob);
      return preview.url;
    }).catch((error) => {
      if (state.previews.get(id) === preview) state.previews.delete(id);
      throw error;
    });
  state.previews.set(id, preview);
  return preview.pending;
}

const previewObserver = new IntersectionObserver((entries) => {
  for (const { target, isIntersecting } of entries) {
    if (!isIntersecting || !state.galleryRequest || !target.isConnected) continue;
    previewObserver.unobserve(target);
    previewURL(target.dataset.photo).then(async (url) => {
      const image = photoImage(url);
      await image.decode();
      if (target.isConnected) target.replaceChildren(image);
    }).catch(() => {});
  }
}, { rootMargin: '100px' });

function addGalleryPage() {
  const area = byId('gallery-photos');
  const photos = state.gallery.photos;
  const next = photos.slice(state.shown, state.shown + pageSize);
  for (const photo of next) {
    const label = photoLabel(photo);
    const dateNotice = photoDateNotice(photo);
    const dateInBadge = dateNotice && gallerySort.value === 'photoDate';
    const description = [label];
    if (dateNotice && !dateInBadge) description.push(dateNotice);
    if (!photo.visible) description.push('Hidden on frame');
    const node = thumbnail(description.join(', '), () => showPhoto(photo));
    node.dataset.photo = photo.id;
    const tile = element('div', 'gallery-tile');
    const meta = element('div', 'gallery-meta');
    meta.setAttribute('aria-hidden', 'true');
    if (!dateInBadge) meta.append(element('span', '', label));
    if (!photo.visible) meta.append(element('span', '', 'Hidden on frame'));
    tile.append(node);
    if (meta.children.length) tile.append(meta);
    if (dateNotice) {
      const badge = element('span', 'photo-date-badge', dateNotice);
      badge.setAttribute('aria-hidden', 'true');
      tile.append(badge);
    }
    area.append(tile);
    previewObserver.observe(node);
  }
  state.shown += next.length;
  byId('load-more').hidden = state.shown >= photos.length;
}

async function showPhoto(photo) {
  const dialog = byId('photo-dialog');
  const image = byId('photo-preview');
  state.openedPhoto = photo;
  const dateNotice = photo.id ? photoDateNotice(photo) : '';
  byId('photo-title').textContent = photo.id && galleryTimestamp(photo) ? photoLabel(photo) : 'Photo preview';
  const badge = byId('photo-date-notice');
  badge.textContent = dateNotice;
  badge.hidden = !dateNotice;
  if (dateNotice) dialog.setAttribute('aria-describedby', 'photo-date-notice');
  else dialog.removeAttribute('aria-describedby');
  byId('photo-actions').hidden = !photo.id;
  byId('display-photo').hidden = !photo.visible || !state.gallery?.canManage;
  byId('delete-photo').hidden = !state.gallery?.canManage;
  image.removeAttribute('src');
  image.alt = photo.id ? 'Photo stored on your frame' : photo.file.name;
  status('photo-status', photo.id ? 'Opening preview…' : '');
  dialog.showModal();
  try {
    const url = photo.id ? await previewURL(photo.id) : photo.url;
    if (state.openedPhoto !== photo || !dialog.open) return;
    image.src = url;
    await image.decode();
    if (state.openedPhoto === photo) status('photo-status');
  } catch (error) {
    if (state.openedPhoto !== photo) return;
    image.removeAttribute('src');
    status('photo-status', 'This preview could not be opened. You can still try downloading the original.', true);
  }
}

async function photoAction(action) {
  const photo = state.openedPhoto;
  if (!photo?.id || state.photoBusy) return;
  const frame = state.frame;
  if (action === 'delete' && !await confirmAction('Delete this photo?', 'This permanently removes the photo from the frame.', 'Delete photo')) return;
  if (state.openedPhoto !== photo || state.frame !== frame) return;
  state.photoBusy = true;
  const controls = byId('photo-dialog').querySelectorAll('button');
  controls.forEach((control) => { control.disabled = true; });
  const query = frameQuery(frame, { id: photo.id });
  try {
    if (action === 'download') {
      status('photo-status', 'Downloading original…');
      const { blob, disposition } = await api(`gallery/photo?${query}`, { binary: true });
      const url = URL.createObjectURL(blob);
      const link = element('a');
      link.href = url;
      link.download = /filename="?([^";]+)"?/i.exec(disposition || '')?.[1] || `stillframe-${photo.id}`;
      link.click();
      setTimeout(() => URL.revokeObjectURL(url), 30_000);
      status('photo-status', 'Download ready.');
    } else if (action === 'display') {
      status('photo-status', 'Sending display request…');
      await api(`gallery/display?${query}`, { method: 'POST' });
      status('photo-status', 'Display request sent.');
    } else {
      status('photo-status', 'Deleting photo…');
      await api(`gallery/photo?${query}`, { method: 'DELETE' });
      byId('photo-dialog').close();
      if (!state.composing && state.frame === frame) await loadGallery();
    }
  } catch (error) {
    status('photo-status', error.message, true);
  } finally {
    state.photoBusy = false;
    controls.forEach((control) => { control.disabled = false; });
  }
}

function setComposing(composing) {
  if (state.composing === composing) return;
  state.composing = composing;
  byId('draft').hidden = !composing;
  byId('gallery').hidden = composing;
  if (composing) clearGallery();
  else loadGallery();
  updateSendControls();
  byId(composing ? 'draft-title' : 'gallery-title').focus({ preventScroll: true });
  window.scrollTo(0, 0);
}

document.querySelector('.skip-link').addEventListener('click', (event) => {
  event.preventDefault();
  byId('workspace').focus();
});
byId('caption').addEventListener('input', updateCaptionCount);
byId('fit').addEventListener('change', updateDraftPreview);
byId('choose-frame').addEventListener('click', openFramePicker);
byId('back-to-gallery').addEventListener('click', () => setComposing(false));
byId('choose-files').addEventListener('click', () => {
  if (state.photos.length) setComposing(true);
  else byId('files').click();
});
byId('add-files').addEventListener('click', () => byId('files').click());
byId('draft-preview').addEventListener('click', () => { if (state.draftPhoto) showPhoto(state.draftPhoto); });
byId('remove-photo').addEventListener('click', () => {
  const selected = state.draftPhoto;
  if (!selected) return;
  const nextIndex = state.photos.indexOf(selected);
  removePhoto(selected);
  state.draftPhoto = state.photos[nextIndex] || state.photos.at(-1) || null;
  renderPhotos();
  status('send-status');
  if (!state.photos.length) setComposing(false);
});
byId('files').addEventListener('change', (event) => {
  const input = event.currentTarget;
  addFiles([...input.files]);
  input.value = '';
});
const dropZone = byId('workspace');
dropZone.addEventListener('dragover', (event) => {
  if (!event.dataTransfer.types.includes('Files')) return;
  event.preventDefault();
  event.dataTransfer.dropEffect = state.sending ? 'none' : 'copy';
  dropZone.classList.toggle('dragging', !state.sending);
});
dropZone.addEventListener('dragleave', (event) => {
  if (!dropZone.contains(event.relatedTarget)) dropZone.classList.remove('dragging');
});
dropZone.addEventListener('drop', (event) => {
  event.preventDefault();
  dropZone.classList.remove('dragging');
  addFiles([...event.dataTransfer.files]);
});
byId('send-photos').addEventListener('click', sendPhotos);
byId('refresh-gallery').addEventListener('click', loadGallery);
gallerySort.addEventListener('change', () => {
  saved('stillframe-gallery-sort', gallerySort.value);
  sortGallery();
});
galleryOrder.addEventListener('change', () => {
  saved('stillframe-gallery-order', galleryOrder.value);
  sortGallery();
});
byId('load-more').addEventListener('click', addGalleryPage);
byId('download-photo').addEventListener('click', () => photoAction('download'));
byId('display-photo').addEventListener('click', () => photoAction('display'));
byId('delete-photo').addEventListener('click', () => photoAction('delete'));
byId('pair-dialog').addEventListener('cancel', (event) => { if (state.pairing) event.preventDefault(); });
byId('photo-dialog').addEventListener('cancel', (event) => { if (state.photoBusy) event.preventDefault(); });
byId('photo-dialog').addEventListener('close', () => {
  state.openedPhoto = null;
  byId('photo-preview').removeAttribute('src');
});
document.querySelectorAll('[data-pair]').forEach((control) => control.addEventListener('click', openPair));
document.querySelectorAll('[data-close]').forEach((control) => {
  control.addEventListener('click', () => control.closest('dialog').close());
});
refreshFrames(saved('stillframe-frame')).then(() => {
  if (location.hash === '#frames') openFramePicker();
}).catch((error) => {
  emptyView(byId('gallery-empty'), 'image', 'Could not load frames', error.message, button('Try again', () => location.reload()));
});
