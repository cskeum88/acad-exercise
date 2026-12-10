import { useCallback, useEffect, useState } from 'react'

/** 처음에 한 번, 이후 seconds 초마다 읽는다. 화면이 보이는 동안만 돈다. reload 로 바로 다시 읽을 수 있다. */
export function useLoad<T>(fn: () => Promise<T>, seconds: number) {
  const [data, setData] = useState<T | null>(null)
  const [error, setError] = useState('')
  const load = useCallback(async () => {
    try {
      setData(await fn())
      setError('')
    } catch (e) {
      setError(e instanceof Error ? e.message : '요청에 실패했어요')
    }
  }, [fn])
  useEffect(() => {
    let timer: number | undefined
    const run = () => {
      window.clearInterval(timer)
      if (document.visibilityState !== 'visible') return
      void load()
      timer = window.setInterval(() => void load(), seconds * 1000)
    }
    run()
    document.addEventListener('visibilitychange', run)
    return () => {
      window.clearInterval(timer)
      document.removeEventListener('visibilitychange', run)
    }
  }, [load, seconds])
  return { data, error, reload: load }
}
