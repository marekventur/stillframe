// SPDX-License-Identifier: GPL-3.0-or-later
//
// Converts a HEIC photo to JPEG for browsers that cannot open HEIC themselves.
// It runs in a worker with its own content security policy (see main.go), so
// only this file may run WebAssembly, and ending the worker frees its memory.
'use strict';

importScripts('vendor/libheif-1.23.7.js');

const ready = new Promise((resolve, reject) => {
  const heif = libheif({
    locateFile: () => 'vendor/libheif-1.23.7.wasm',
    // In a worker this is called before libheif() returns, so wait for that.
    onRuntimeInitialized: () => queueMicrotask(() => resolve(heif)),
    onAbort: reject,
  });
});

// libheif returns pixels without their colour profile. iPhones save Display P3;
// read as sRGB, those photos would look washed out. The profile is named in the
// file's header, either in an ICC profile or by number (12, SMPTE EG 432-1).
function colorSpace(bytes) {
  const header = new TextDecoder('latin1').decode(bytes.subarray(0, 1 << 18));
  const isP3 = header.includes([...'Display P3'].map((letter) => `\0${letter}`).join(''))
    || header.includes('Display P3') || header.includes('colrnclx\0\x0c');
  return isP3 ? 'display-p3' : 'srgb';
}

// libheif fills the missing part of a half-downloaded photo with green instead of
// failing. The file is a row of boxes that start with their length, so the last
// one shows whether the file is complete.
function isComplete(bytes) {
  const view = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength);
  let offset = 0;
  while (offset + 8 <= bytes.length) {
    let size = view.getUint32(offset);
    if (size === 0) return true; // The last box runs to the end of the file.
    if (size === 1 && offset + 16 <= bytes.length) size = Number(view.getBigUint64(offset + 8));
    if (size < 8) return false;
    offset += size;
  }
  return offset === bytes.length;
}

async function convert(file, maxSide) {
  const heif = await ready;
  const bytes = new Uint8Array(await file.arrayBuffer());
  if (!isComplete(bytes)) throw new Error('The file is incomplete.');
  const images = new heif.HeifDecoder().decode(bytes);
  const image = images.find((item) => item.is_primary()) || images[0];
  if (!image) throw new Error('No photo found.');

  // Rotation and mirroring are already applied by libheif.
  const width = image.get_width();
  const height = image.get_height();
  const pixels = new ImageData(width, height, { colorSpace: colorSpace(bytes) });
  await new Promise((resolve, reject) => {
    image.display(pixels, (done) => (done ? resolve() : reject(new Error('Could not decode the photo.'))));
  });
  const full = new OffscreenCanvas(width, height);
  full.getContext('2d').putImageData(pixels, 0, 0);

  const ratio = Math.min(1, maxSide / Math.max(width, height));
  const canvas = new OffscreenCanvas(Math.max(1, Math.round(width * ratio)), Math.max(1, Math.round(height * ratio)));
  const context = canvas.getContext('2d', { alpha: false });
  context.fillStyle = '#fff';
  context.fillRect(0, 0, canvas.width, canvas.height);
  context.imageSmoothingQuality = 'high';
  context.drawImage(full, 0, 0, canvas.width, canvas.height);
  return canvas.convertToBlob({ type: 'image/jpeg', quality: 0.9 });
}

// libheif decodes in a callback of its own, so a crash in there arrives here
// instead of in convert().
self.addEventListener('unhandledrejection', () => self.postMessage(null));

self.addEventListener('message', async ({ data }) => {
  try {
    self.postMessage(await convert(data.file, data.maxSide));
  } catch {
    self.postMessage(null);
  }
});
