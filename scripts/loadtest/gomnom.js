// SPDX-License-Identifier: MPL-2.0
// k6 load test: members of one household using the PWA's API at once.
// Run through scripts/loadtest/run.sh, which prepares the data.
import http from 'k6/http'
import { check, sleep } from 'k6'

const BASE = __ENV.BASE_URL
const HH = __ENV.HOUSEHOLD
const WEEK = __ENV.WEEK
const COOKIE = __ENV.COOKIE // one session for all virtual users (sign-in is rate-limited)
const CSRF = __ENV.CSRF

export const options = {
  scenarios: {
    members: { executor: 'ramping-vus', startVUs: 1, stages: [
      { duration: '20s', target: Number(__ENV.VUS || 20) },
      { duration: '60s', target: Number(__ENV.VUS || 20) },
      { duration: '10s', target: 0 },
    ] },
  },
  thresholds: {
    http_req_failed: ['rate<0.01'],
    'http_req_duration{kind:read}': ['p(95)<500'],
    'http_req_duration{kind:write}': ['p(95)<1000'],
  },
}

const headers = { Cookie: COOKIE, 'X-CSRF-Token': CSRF, 'Content-Type': 'application/json' }
const get = (path) => http.get(`${BASE}/api/v1${path}`, { headers, tags: { kind: 'read', name: path.replace(/[0-9a-f-]{36}/g, ':id') } })

export default function () {
  const reads = [
    `/me`,
    `/households/${HH}/cycles/${WEEK}`,
    `/households/${HH}/plans/${WEEK}`,
    `/households/${HH}/shopping/${WEEK}`,
    `/households/${HH}/recipes?limit=50`,
    `/households/${HH}/pantry`,
    `/households/${HH}/ratings`,
  ]
  for (const path of reads) check(get(path), { 'status 200': (r) => r.status === 200 })
  const list = get(`/households/${HH}/shopping/${WEEK}`).json()
  const item = list.items[Math.floor(Math.random() * list.items.length)]
  if (item) {
    const r = http.patch(`${BASE}/api/v1/households/${HH}/shopping-items/${item.id}`, JSON.stringify({ checked: !item.checked }),
      { headers, tags: { kind: 'write', name: 'shopping-item' } })
    check(r, { 'toggle 200': (x) => x.status === 200 })
  }
  sleep(1)
}
