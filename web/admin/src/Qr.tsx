import qrcode from 'qrcode-generator'

/**
 * 기기에 붙일 QR (3.7). 내용은 https://도메인/d/기기번호 이다.
 * 학생이 휴대폰 기본 카메라로 찍으면 학생 화면이 열리고, 화면 안의 스캔으로 찍어도 같은 번호를 얻는다.
 * 인쇄해서 기기에 붙이므로 흰 여백을 둔 검은 네모로만 그린다.
 */
export function DeviceQr({ number, url }: { number: string; url: string }) {
  const qr = qrcode(0, 'M')
  qr.addData(url)
  qr.make()
  const n = qr.getModuleCount()
  let d = ''
  for (let r = 0; r < n; r++) for (let c = 0; c < n; c++) if (qr.isDark(r, c)) d += `M${c} ${r}h1v1h-1z`
  const m = 4 // 조용한 여백(quiet zone): 4칸
  return (
    <figure className="qr" data-testid={`qr-${number}`} data-url={url}>
      <svg viewBox={`${-m} ${-m} ${n + 2 * m} ${n + 2 * m}`} width="180" height="180" shapeRendering="crispEdges" role="img" aria-label={`${number} QR 코드`}>
        <rect x={-m} y={-m} width={n + 2 * m} height={n + 2 * m} fill="#fff" />
        <path d={d} fill="#000" />
      </svg>
      <figcaption>
        <strong>{number}</strong>
        <small>{url}</small>
      </figcaption>
    </figure>
  )
}

/** 관리자 화면과 학생 화면은 같은 도메인에 있다(Caddy). 등록 응답이 아닌 곳에서는 이 화면의 주소로 QR 주소를 만든다. */
export const qrUrlOf = (number: string) => `${window.location.origin}/d/${number}`
