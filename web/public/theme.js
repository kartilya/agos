// Sets the colour mode before first paint: the stored choice, else the system's.
// A separate file because the server's policy allows no inline scripts.
;(function () {
  var mode = null
  try {
    mode = localStorage.getItem('agos-mode')
  } catch (_) {
    /* storage blocked: follow the system */
  }
  if (mode !== 'light' && mode !== 'dark') {
    mode = window.matchMedia && window.matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light'
  }
  document.documentElement.setAttribute('data-mode', mode)
})()
