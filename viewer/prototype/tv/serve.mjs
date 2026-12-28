import { readFile, realpath } from 'node:fs/promises'
import { createServer } from 'node:http'
import { join } from 'node:path'

const files = new Map([
  ['/index.html', 'text/html; charset=utf-8'],
  ['/style.css', 'text/css; charset=utf-8'],
  ['/mode.css', 'text/css; charset=utf-8'],
  ['/mode.js', 'text/javascript; charset=utf-8'],
  ['/reader.js', 'text/javascript; charset=utf-8'],
  ['/app.js', 'text/javascript; charset=utf-8'],
  ['/art/covers.png', 'image/png'],
  ['/art/more.png', 'image/png'],
  ['/art/spread.png', 'image/png'],
])

createServer(async (req, res) => {
  res.setHeader('Cache-Control', 'no-store')
  if (req.method !== 'GET' && req.method !== 'HEAD') {
    return res.writeHead(405, { Allow: 'GET, HEAD' }).end()
  }
  const [path] = req.url.split('?', 1)
  const route = path === '/' ? '/index.html' : path
  const type = files.get(route)
  if (!type) return res.writeHead(404).end()

  try {
    const file = join(import.meta.dirname, route)
    if (await realpath(file) !== file) return res.writeHead(404).end()
    const data = await readFile(file)
    res.writeHead(200, { 'Content-Type': type, 'Content-Length': data.length })
    res.end(req.method === 'HEAD' ? undefined : data)
  } catch {
    res.writeHead(404).end()
  }
}).listen(4188, '127.0.0.1', () => console.log('http://127.0.0.1:4188/'))
