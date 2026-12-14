// Inlined from apps/web/public/interstorm-logo.svg at toolbar size. The brand
// mark is a single theme-agnostic glyph (brand blue lighthouse from the
// sprite's i-zap symbol), so the light and dark constants are identical and the
// toolbar can keep toggling them by prefers-color-scheme without a second
// artwork; the on-page UI follows prefers-color-scheme like the rest (styles.ts).

const LOGO_SVG = `<svg width="14" height="14" viewBox="0 0 216.23 211.63" fill="#2F2FF2" stroke="none" xmlns="http://www.w3.org/2000/svg">
<path d="M158,188.81H58.3a3.38,3.38,0,0,0-3.38,3.38v16.06a3.38,3.38,0,0,0,3.38,3.38H158a3.38,3.38,0,0,0,3.38-3.38V192.2A3.38,3.38,0,0,0,158,188.81Zm-3.38,12.68a3,3,0,0,1-3,3H64.64a3,3,0,0,1-3-3V199a3,3,0,0,1,3-3h87.05a3,3,0,0,1,3,3Z"/>
<rect x="69.71" y="177.66" width="76.91" height="11.17"/>
<path d="M139.86,72.69H76.47a2.53,2.53,0,0,0-2.54,2.54v16.9a2.53,2.53,0,0,0,2.54,2.54h63.39a2.53,2.53,0,0,0,2.54-2.54V75.22A2.53,2.53,0,0,0,139.86,72.69ZM89.21,87.38H81.6V79.77h7.61Zm15.05,0H96.65V79.77h7.61Zm15.05,0h-7.61V79.77h7.61Zm15.05,0h-7.61V79.77h7.61Z"/>
<path d="M133.45,94.66H81.69l-3.7,83h59.16Zm-45.32.07h20.28l-11,11L87.29,115.86Q87.71,105.3,88.14,94.73Zm16.48,79H86v-9.3l43.1-43.1q.42,13.1.85,26.2Z"/>
<rect x="81.8" y="45.13" width="7.18" height="27.89"/>
<rect x="127.01" y="45.13" width="7.18" height="27.89"/>
<rect x="73.51" y="38.88" width="69.31" height="6.76" rx="3" ry="3"/>
<path d="M111.52,12.1A2.53,2.53,0,0,1,109,14.37h-1.69a2.53,2.53,0,0,1-2.51-2.27C93.8,13.84,85.35,24,85.35,36.34c0,.85,0,1.7.12,2.54h45.4c.08-.84.12-1.68.12-2.54C131,24,122.53,13.84,111.52,12.1Z"/>
<path d="M107.32,14.37H109a2.53,2.53,0,0,0,2.51-2.27,2.51,2.51,0,0,0,0-.27V2.54A2.54,2.54,0,0,0,109,0h-1.69a2.54,2.54,0,0,0-2.54,2.54v9.3a2.51,2.51,0,0,0,0,.27A2.53,2.53,0,0,0,107.32,14.37Z"/>
<rect x="-1.6" y="29.52" width="69.31" height="6.76" rx="3" ry="3" transform="translate(12.51 -8.97) rotate(19)"/>
<rect x="148.52" y="82.77" width="69.31" height="6.76" rx="3" ry="3" transform="matrix(0.95, 0.33, -0.33, 0.95, 38.03, -54.94)"/>
<rect x="-1.6" y="82.62" width="69.31" height="6.76" rx="3" ry="3" transform="translate(-26.2 15.45) rotate(-19)"/>
<rect x="148.52" y="28.53" width="69.31" height="6.76" rx="3" ry="3" transform="translate(-0.41 61.37) rotate(-19)"/>
</svg>`;

export const INTERSTORM_LOGO_LIGHT_SVG = LOGO_SVG;
export const INTERSTORM_LOGO_DARK_SVG = LOGO_SVG;
