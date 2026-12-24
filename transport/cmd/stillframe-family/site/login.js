// SPDX-License-Identifier: GPL-3.0-or-later
'use strict';

const show = document.getElementById('show');
show.closest('label').hidden = false;
show.addEventListener('change', () => {
  document.getElementById('password').type = show.checked ? 'text' : 'password';
});
