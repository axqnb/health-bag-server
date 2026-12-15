export async function request(path, { params, signal } = {}) {
  const query = params ? '?' + new URLSearchParams(params) : ''
  const response = await fetch('/api' + path + query, { signal })
  if (!response.ok) {
    const plain = response.headers.get('content-type')?.includes('text/plain')
    const message = plain ? (await response.text()).trim() : ''
    throw new Error(message || '诊断 API 暂不可用，请检查后端和代理地址。')
  }
  return response.json()
}
