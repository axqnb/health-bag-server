export async function request(path, { params, signal, body } = {}) {
  const query = params ? '?' + new URLSearchParams(params) : ''
  const options = { signal }
  if (body != null) {
    options.method = 'POST'
    options.headers = { 'Content-Type': 'application/json' }
    options.body = JSON.stringify(body)
  }
  const response = await fetch('/api' + path + query, options)
  if (!response.ok) {
    const plain = response.headers.get('content-type')?.includes('text/plain')
    const message = plain ? (await response.text()).trim() : ''
    const error = new Error(message || '诊断 API 暂不可用，请检查后端和代理地址。')
    error.status = response.status
    throw error
  }
  return response.json()
}
