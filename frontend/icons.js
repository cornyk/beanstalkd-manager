// Line icons (24×24, stroked). They look the same on every OS, unlike emoji.
const ICON_PATHS = {
  logo: 'M4 7h10M4 12h10M4 17h6.5M17 8.5l3.5 3.5-3.5 3.5',
  server: 'M4 4h16v6H4zM4 14h16v6H4zM8 7h.01M8 17h.01',
  lock: 'M6 11h12v9H6zM8.5 11V8a3.5 3.5 0 0 1 7 0v3',
  key: 'M14.5 13.5a5 5 0 1 0-3.9-3.9L3 17.2V21h3.8v-2.2H9V16.5h2.3zM16.5 7.5h.01',
  hash: 'M5 9h14M5 15h14M10 4 8 20M16 4l-2 16',
  terminal: 'M4 5h16v14H4zM7.5 9.5 10 12l-2.5 2.5M12 15h4.5',
  chart: 'M4 20h16M7 16v-5M12 16V7M17 16v-8',
  clock: 'M12 21a9 9 0 1 0 0-18 9 9 0 0 0 0 18zM12 7.5V12l3 2',
  layers: 'M12 3.5 21 8l-9 4.5L3 8zM3 12.5l9 4.5 9-4.5M3 16.5 12 21l9-4.5',
  pause: 'M8 5v14M16 5v14',
  play: 'M7 4.5v15l12-7.5z',
  zap: 'M13 3 5 13.5h6L10.5 21 19 10h-6z',
  more: 'M5 12h.01M12 12h.01M19 12h.01',
  archiveDown: 'M4 4h16v4H4zM5 8v11a1 1 0 0 0 1 1h12a1 1 0 0 0 1-1V8M12 11v5.5M9.5 14l2.5 2.5 2.5-2.5',
  move: 'M4 12h15M14 7l5 5-5 5',
  chevronDown: 'M6 9l6 6 6-6',
  sidebar: 'M4 5h16v14H4zM9.5 5v14',
  upload: 'M12 15V4M7.5 8.5 12 4l4.5 4.5M5 20h14',
  download: 'M12 4v11M7.5 10.5 12 15l4.5-4.5M5 20h14',
  power: 'M12 3.5v8M7.2 6.6a8 8 0 1 0 9.6 0',
  trash: 'M4 7h16M9.5 7V4.5h5V7M6 7l1 13h10l1-13M10 11v5.5M14 11v5.5',
  refresh: 'M20 11.5A8 8 0 0 0 5.6 6.4L4 8M4 4v4h4M4 12.5a8 8 0 0 0 14.4 5.1L20 16M20 20v-4h-4',
  search: 'M11 18a7 7 0 1 0 0-14 7 7 0 0 0 0 14zM20 20l-4-4',
  x: 'M6 6l12 12M18 6 6 18',
  chevron: 'M9 6l6 6-6 6',
  sun: 'M12 16a4 4 0 1 0 0-8 4 4 0 0 0 0 8zM12 2.5v2M12 19.5v2M4.6 4.6l1.4 1.4M18 18l1.4 1.4M2.5 12h2M19.5 12h2M4.6 19.4 6 18M18 6l1.4-1.4',
  moon: 'M20 14.5A8.5 8.5 0 0 1 9.5 4 8.5 8.5 0 1 0 20 14.5z',
  monitor: 'M3 4.5h18v11H3zM8 20h8M12 15.5V20',
  settings: 'M14 3H7a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V8zM14 3v5h5M9 13h6M9 17h6',
  globe: 'M12 21a9 9 0 1 0 0-18 9 9 0 0 0 0 18zM3 12h18M12 3c2.5 2.5 3.5 5.5 3.5 9s-1 6.5-3.5 9c-2.5-2.5-3.5-5.5-3.5-9s1-6.5 3.5-9z',
  check: 'M5 12.5l4.5 4.5L19 7.5',
  alert: 'M12 3.5 21.5 20h-19zM12 10v4.5M12 17.5h.01',
  inbox: 'M3 13h5l1.5 3h5L16 13h5M5.5 5h13L21 13v6H3v-6z',
  plus: 'M12 5v14M5 12h14',
  pencil: 'M4 20h4L19 9l-4-4L4 16zM13.5 6.5l4 4',
  copy: 'M9 8h10a1 1 0 0 1 1 1v10a1 1 0 0 1-1 1H9a1 1 0 0 1-1-1V9a1 1 0 0 1 1-1zM16 8V5a1 1 0 0 0-1-1H5a1 1 0 0 0-1 1v10a1 1 0 0 0 1 1h3',
};

function icon(name, size = 16) {
  const d = ICON_PATHS[name] || ICON_PATHS.more;
  return `<svg class="ic" viewBox="0 0 24 24" width="${size}" height="${size}" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="${d}"/></svg>`;
}
