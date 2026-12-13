import http from 'k6/http';
import { check } from 'k6';

const API = __ENV.CEAP_API_URL;
const TOKEN = __ENV.CEAP_TOKEN;
const PROGRAM = __ENV.CEAP_PROGRAM || 'catalog-fill';
const RATE = Number(__ENV.RATE || 50);
const DURATION = __ENV.DURATION || '10m';

const ROUTES = ['/health', '/datasets', '/programs', '/apps', `/programs/${PROGRAM}`];

export const options = {
  scenarios: {
    reads: { executor: 'constant-arrival-rate', rate: RATE, timeUnit: '1s', duration: DURATION, preAllocatedVUs: 50, maxVUs: 200 },
  },
  summaryTrendStats: ['min', 'med', 'p(95)', 'p(99)', 'max', 'count'],
  thresholds: { 'http_req_duration{expected_response:true}': ['p(95)<300'], checks: ['rate>0.999'] },
};

export default function () {
  const route = ROUTES[__ITER % ROUTES.length];
  const res = http.get(`${API}${route}`, { headers: { Authorization: `Bearer ${TOKEN}` }, tags: { route } });
  check(res, { 'status 200': (r) => r.status === 200 });
}
