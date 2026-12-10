// Toss Payments JS SDK v2 (standard), loaded only when a toss checkout is needed.
declare global {
  interface Window {
    TossPayments?: TossPaymentsFactory
  }
}
interface TossPaymentsFactory {
  (clientKey: string): {
    payment(opts: { customerKey: string }): {
      requestPayment(req: {
        method: 'CARD'
        amount: { currency: 'KRW'; value: number }
        orderId: string
        orderName: string
        successUrl: string
        failUrl: string
      }): Promise<void>
    }
  }
  ANONYMOUS: string
}

const SDK_URL = 'https://js.tosspayments.com/v2/standard'
let loading: Promise<TossPaymentsFactory> | undefined

function loadSdk(): Promise<TossPaymentsFactory> {
  loading ??= new Promise((resolve, reject) => {
    if (window.TossPayments) return resolve(window.TossPayments)
    const s = document.createElement('script')
    s.src = SDK_URL
    s.onload = () =>
      window.TossPayments ? resolve(window.TossPayments) : reject(new Error('결제 모듈을 불러오지 못했어요'))
    s.onerror = () => {
      loading = undefined
      reject(new Error('결제 모듈을 불러오지 못했어요'))
    }
    document.head.appendChild(s)
  })
  return loading
}

export async function requestTossPayment(p: {
  clientKey: string
  orderId: string
  orderName: string
  amount: number
}): Promise<void> {
  const TossPayments = await loadSdk()
  await TossPayments(p.clientKey)
    .payment({ customerKey: TossPayments.ANONYMOUS })
    .requestPayment({
      method: 'CARD',
      amount: { currency: 'KRW', value: p.amount },
      orderId: p.orderId,
      orderName: p.orderName,
      successUrl: window.location.origin + '/payments/success',
      failUrl: window.location.origin + '/payments/fail',
    })
}
