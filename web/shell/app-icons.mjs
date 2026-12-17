// App art in a 24-unit viewBox. Keep details large enough for 13px captions.
// Plain Lucide symbols remain available for controls and privilege warnings.
const folder = `
  <path fill="#cf701d" d="M1 5Q1 3 3 3H9L12 6H21Q23 6 23 8V19Q23 21 21 21H3Q1 21 1 19Z"/>
  <path fill="#fff3c4" d="M3 8H21V14H3Z"/>
  <rect fill="#ffbd38" x="1" y="10" width="22" height="11" rx="2"/>`;
const paper = `
  <path fill="#eaf6ff" stroke="#5386ba" stroke-width="1.5" d="M4 2H15L20 7V22H4Z"/>
  <path fill="#80b9ed" d="M14 2V8H20Z"/>
  <path stroke="#49769f" d="M8 11H15M8 15H12"/>`;
const screen = `
  <rect x="1" y="3" width="22" height="18" rx="4" fill="#162942" stroke="#7395bb" stroke-width="1.5"/>`;

const art = {
  folder,
  'folder-code': folder + '<path stroke="#643011" d="M9 13L6 15.5L9 18M15 13L18 15.5L15 18"/>',
  terminal: screen + '<path stroke="#61efbd" stroke-width="2.5" d="M6 8L10 12L6 16"/><path stroke="white" d="M13 16H18"/>',
  activity: screen + '<path stroke="#65eb96" d="M3 13H7L10 7L14 17L17 11H21"/>',
  monitor: '<path stroke="#7d91ac" stroke-width="3" d="M12 16V21M7 21H17"/><rect x="1" y="3" width="22" height="15" rx="3" fill="#24539e"/><path fill="#60d5ff" d="M3 5H21V15H3Z"/>',
  image: `
    <rect x="1" y="2" width="22" height="20" rx="4" fill="#59baff"/>
    <circle cx="16" cy="8" r="3" fill="#ffe57c"/>
    <path fill="#176e73" d="M1 17L8 9L19 22H5Q1 22 1 18Z"/>
    <path fill="#77d575" d="M7 22L18 12L23 17V18Q23 22 19 22Z"/>`,
  'file-text': paper,
  'scroll-text': paper + '<rect fill="#c37e42" x="2" y="18" width="20" height="5" rx="2"/>',
  'file-pen': paper + '<path stroke="#b74e20" stroke-width="5" d="M12 21L21 12"/><path stroke="#ffba32" stroke-width="3" d="M13 20L21 12"/>',
  package: `
    <path fill="#ffcc78" d="M1 6L12 1L23 6L12 12Z"/>
    <path fill="#e69940" d="M1 6L12 12V23L1 17Z"/>
    <path fill="#ac582b" d="M23 6L12 12V23L23 17Z"/>
    <path fill="#fff0bf" d="M6 4L9 2.5L20 8V13L17 14V10Z"/>`,
  bot: `
    <path stroke="#8e82f6" stroke-width="3" d="M12 3V9M2 12V16M22 12V16"/>
    <rect x="3" y="6" width="18" height="15" rx="5" fill="#a698ff"/>
    <rect x="5" y="9" width="14" height="9" rx="4" fill="#292356"/>
    <path stroke="#67fff0" stroke-width="2.5" d="M9 13V14M15 13V14"/>
    <circle cx="12" cy="3" r="2" fill="#ffc45e"/>`,
};

// Two-tone tiles reuse the curated outlines at build time.
const tiles = {
  info: '#1973cf', 'layout-dashboard': '#3866c4', 'flask-conical': '#078279',
  'list-checks': '#087b68', 'square-code': '#2965cb', settings: '#536786',
  music: '#cf3261', 'list-music': '#9939b7', radio: '#c34e22',
  'hard-drive': '#52637a', 'shield-check': '#197863', 'server-cog': '#486289',
  network: '#087a96', sparkles: '#7943d2',
};

export function appIcon(name, outline) {
  const color = tiles[name];
  if (!color) return Object.hasOwn(art, name) ? `<g stroke="none">${art[name]}</g>` : outline;
  return `<g stroke="none"><rect x="1" y="1" width="22" height="22" rx="6" fill="${color}"/>
    <path fill="white" fill-opacity=".16" d="M1 7Q1 1 7 1H17Q23 1 23 7L1 16Z"/></g>
    <g transform="translate(3 3) scale(.75)" stroke="white" stroke-width="2.5">${outline}</g>`;
}
