// Evaluated on first import, so it is correct even in module-level code of
// views (ES modules run their imports before main.tsx's own statements).
export const isMac = /Mac/i.test(navigator.platform || navigator.userAgent)
