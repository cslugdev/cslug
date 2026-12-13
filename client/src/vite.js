// The Vite plugin for cslug apps: builds the client entry and every island component into public/build with a
// manifest the Go server reads, and in development tells the server where the dev server is (public/build/hot).
import fs from 'node:fs'
import path from 'node:path'

/** Where a stylesheet entry is looked for when `styles` is not given: the first that exists. */
const DEFAULT_STYLES = ['ui/styles/app.css', 'ui/styles/app.scss', 'ui/styles/app.sass', 'ui/styles/app.less']

/**
 * @param {{ entry?: string, islands?: string[], styles?: string[], publicDir?: string }} [options]
 *   entry: the browser entry (ui/client.ts); islands: folders holding island components; styles: stylesheet
 *   entries, linked in every page's <head> (the first of ui/styles/app.{css,scss,sass,less} by default; import them
 *   here, not from the entry); publicDir: public
 */
export function cslug(options = {}) {
  const entry = options.entry ?? 'ui/client.ts'
  const publicDir = options.publicDir ?? 'public'
  const islandDirs = options.islands ?? ['ui/components', 'modules/*/components']
  let root = process.cwd()
  let hotFile
  let styles = []
  return {
    name: 'cslug',
    config(config, { command }) {
      root = config.root ? path.resolve(config.root) : process.cwd()
      styles = options.styles ?? DEFAULT_STYLES.filter((f) => fs.existsSync(path.join(root, f))).slice(0, 1)
      const inputs = [entry, ...styles, ...findIslands(root, islandDirs)]
      return {
        base: command === 'build' ? '/build/' : '/',
        publicDir: false,
        build: {
          manifest: true,
          outDir: path.join(publicDir, 'build'),
          emptyOutDir: true,
          assetsDir: 'assets',
          // islands are loaded with import(): their chunks must keep their default export
          rollupOptions: { input: inputs, preserveEntrySignatures: 'exports-only' },
        },
        server: { cors: true, strictPort: true, port: config.server?.port ?? 5173 },
      }
    },
    configureServer(server) {
      hotFile = path.join(root, publicDir, 'build', 'hot')
      server.httpServer?.once('listening', () => {
        const address = server.httpServer.address()
        const host = server.config.server.host && server.config.server.host !== true ? server.config.server.host : 'localhost'
        const url = server.config.server.origin ?? `${server.config.server.https ? 'https' : 'http'}://${host}:${address.port}`
        fs.mkdirSync(path.dirname(hotFile), { recursive: true })
        // the server reads the URL, then the stylesheets to link (so pages paint styled in development too)
        fs.writeFileSync(hotFile, [url, ...styles].join('\n'))
      })
      const clean = () => {
        if (hotFile && fs.existsSync(hotFile)) fs.rmSync(hotFile)
      }
      process.once('exit', clean)
      for (const sig of ['SIGINT', 'SIGTERM', 'SIGHUP']) process.once(sig, () => (clean(), process.exit()))
    },
  }
}

/** Every .vue file in the island folders ("modules/*" patterns match one level), relative to root. */
export function findIslands(root, dirs) {
  const out = []
  for (const pattern of dirs) {
    const parts = pattern.split('/')
    const walk = (base, i) => {
      if (i === parts.length) {
        if (!fs.existsSync(base)) return
        for (const f of fs.readdirSync(base).sort()) if (f.endsWith('.vue')) out.push(path.relative(root, path.join(base, f)).split(path.sep).join('/'))
        return
      }
      if (parts[i] === '*') {
        if (!fs.existsSync(base)) return
        for (const d of fs.readdirSync(base, { withFileTypes: true }).sort((a, b) => a.name.localeCompare(b.name)))
          if (d.isDirectory()) walk(path.join(base, d.name), i + 1)
      } else walk(path.join(base, parts[i]), i + 1)
    }
    walk(root, 0)
  }
  return out
}
