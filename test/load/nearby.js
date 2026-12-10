// 조회 속도 (AD-P001): 학생 2천 명이 지도 화면을 열어 두고 주변 조회를 폴링할 때 95%가 1초 안에 답하는가.
// make load 가 시연용 스택(make up) 옆에 k6 컨테이너를 띄워 Caddy 를 거쳐 부른다(HTTPS, gzip).
//
// - 학생 한 명 = 가상 사용자(VU) 하나. 화면처럼 /api/nearby 를 부르고 폴링 간격(POLL_SECONDS, 기본 5초)만큼 쉰다.
//   2천 명이면 초당 약 400건이다 (A6 의 추정과 같다).
// - 로그인은 setup 에서 시연 로그인으로 학생 4명의 세션을 받아 나눠 쓴다. /api/nearby 는 학생마다 같은 메모리 목록을
//   돌려주므로, 세션을 나눠 써도 서버가 하는 일은 같다.
// - 1분에 걸쳐 2천 명까지 늘리고, 2분 동안 유지한 뒤 줄인다. 기준을 넘으면 k6 가 실패로 끝난다.
import http from 'k6/http'
import { check, sleep } from 'k6'

const BASE = __ENV.BASE_URL || 'https://localhost'
const USERS = Number(__ENV.USERS || 2000)
const POLL = Number(__ENV.POLL_SECONDS || 5)
const HOLD = __ENV.HOLD || '2m'
const PASSWORD = __ENV.DEMO_PASSWORD || 'demo1234'
const ACCOUNTS = ['student-a', 'student-b', 'student-c', 'student-d']

export const options = {
  insecureSkipTLSVerify: true, // 개발자 PC 의 Caddy 로컬 인증서
  hosts: __ENV.TARGET_IP ? { localhost: __ENV.TARGET_IP } : {}, // 컨테이너 안에서 localhost 를 Caddy 로 보낸다
  discardResponseBodies: true,
  scenarios: {
    polling: {
      executor: 'ramping-vus',
      startVUs: 0,
      stages: [
        { duration: '1m', target: USERS },
        { duration: HOLD, target: USERS },
        { duration: '15s', target: 0 },
      ],
      gracefulRampDown: '10s',
    },
  },
  thresholds: {
    'http_req_duration{name:nearby}': ['p(95)<1000'],
    'http_req_failed{name:nearby}': ['rate<0.01'],
    checks: ['rate>0.99'],
    'http_reqs{name:nearby}': [`count>${USERS * 10}`], // 조회가 실제로 충분히 일어났다 (헛통과 방지)
  },
  summaryTrendStats: ['avg', 'med', 'p(90)', 'p(95)', 'p(99)', 'max'],
}

function login(account) {
  const jar = http.cookieJar()
  const start = http.get(`${BASE}/auth/login`, { redirects: 1, responseType: 'text' })
  const state = decodeURIComponent((start.url.match(/[?&]state=([^&]+)/) || [])[1] || '') // /demo/login?state=...
  const res = http.post(`${BASE}/demo/login`, { state, account, password: PASSWORD }, { responseType: 'text' })
  const session = (jar.cookiesForURL(`${BASE}/`).cm_session || [])[0]
  if (res.status !== 200 || !session) throw new Error(`로그인 실패: ${account} ${res.status}`)
  return `cm_session=${session}`
}

export function setup() {
  return { cookies: ACCOUNTS.map(login) }
}

export default function (data) {
  const cookie = data.cookies[__VU % data.cookies.length]
  const res = http.get(`${BASE}/api/nearby`, {
    headers: { Cookie: cookie, 'Accept-Encoding': 'gzip' },
    tags: { name: 'nearby' },
  })
  check(res, { '200': (r) => r.status === 200 })
  sleep(POLL)
}
