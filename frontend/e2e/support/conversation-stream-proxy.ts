import { createServer, request, type ServerResponse } from 'node:http'

export async function createConversationStreamProxy(target: string, stream: 'history' | 'list' = 'history') {
  const activeStreams = new Set<ServerResponse>()
  let paused: Promise<void> | undefined
  let release: (() => void) | undefined

  const server = createServer(async (incoming, outgoing) => {
    const url = new URL(incoming.url ?? '/', target)
    const isControlledStream = stream === 'list'
      ? url.pathname === '/api/conversations/events'
      : /^\/api\/conversations\/\d+\/events$/.test(url.pathname)
    if (isControlledStream) {
      if (paused) {
        await paused
      }
      if (outgoing.destroyed) {
        return
      }
      activeStreams.add(outgoing)
      outgoing.once('close', () => activeStreams.delete(outgoing))
    }

    const upstream = request(url, { method: incoming.method, headers: incoming.headers }, (response) => {
      outgoing.writeHead(response.statusCode ?? 502, response.headers)
      outgoing.flushHeaders()
      response.on('error', () => outgoing.destroy())
      response.pipe(outgoing)
    })
    upstream.on('error', () => outgoing.destroy())
    outgoing.once('close', () => upstream.destroy())
    incoming.pipe(upstream)
  })

  await new Promise<void>((resolve, reject) => {
    server.once('error', reject)
    server.listen(0, '127.0.0.1', resolve)
  })
  const address = server.address()
  if (!address || typeof address === 'string') {
    throw new Error('Expected a TCP address for the browser test proxy')
  }

  function resume() {
    release?.()
    paused = undefined
    release = undefined
  }

  return {
    url: `http://127.0.0.1:${address.port}`,
    pause() {
      if (paused) {
        return
      }
      paused = new Promise((resolve) => {
        release = resolve
      })
      for (const stream of activeStreams) {
        stream.destroy()
      }
    },
    resume,
    close() {
      resume()
      return new Promise<void>((resolve, reject) => {
        server.close((error) => (error ? reject(error) : resolve()))
        server.closeAllConnections()
      })
    },
  }
}
