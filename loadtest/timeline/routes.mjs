// The only CEAP routes the timeline driver may call. The driver acts as a customer who uploads a file and then
// touches nothing: it signs in, uploads, and reads the timeline. Every start, rerun, confirm or admin route is refused
// before any request leaves the driver.

export const ALLOWED = [
  ['POST', '/dev/login'],
  ['POST', '/datasets'],
  ['POST', '/datasets/{id}/upload/parts'],
  ['POST', '/datasets/{id}/upload/complete'],
  ['GET', '/datasets/{id}'],
  ['GET', '/datasets/{id}/timeline'],
];

const ID = '[a-z][a-z0-9_]{1,39}';

function toPattern(path) {
  return new RegExp(`^${path.replace('{id}', ID)}$`);
}

const PATTERNS = ALLOWED.map(([method, path]) => [method, toPattern(path)]);

/** isAllowed is whether the driver may send this method to this API path; the query string is ignored. */
export function isAllowed(method, path) {
  const bare = path.split('?')[0].replace(/\/+$/, '') || '/';
  return PATTERNS.some(([m, re]) => m === method.toUpperCase() && re.test(bare));
}

/** checkRoute throws on a route the driver must never call. */
export function checkRoute(method, path) {
  if (!isAllowed(method, path)) throw new Error(`the timeline driver never calls ${method} ${path}`);
}

// Page reads the browser may make while the upload page is open. A read under /families or a dataset's own pages can
// start work in the background (questions asked on read), so the browser may not make those.
const PAGE_READS = /^\/(health|me|apps|datasets|programs|org\/[a-z/]+|config|capabilities|attention|inbox)$/;

/** isPageReadAllowed is whether the upload page may make this read; anything else from the browser is aborted. */
export function isPageReadAllowed(method, path) {
  const bare = path.split('?')[0].replace(/\/+$/, '');
  return isAllowed(method, bare) || (method.toUpperCase() === 'GET' && PAGE_READS.test(bare));
}
