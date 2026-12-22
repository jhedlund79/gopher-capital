import { createHash } from 'node:crypto'
import { readdirSync, readFileSync, statSync } from 'node:fs'
import path from 'node:path'

import type { Plugin } from 'vite'

function publicFiles(dir: string, prefix = ''): string[] {
  const out: string[] = []
  for (const name of readdirSync(dir)) {
    const full = path.join(dir, name)
    if (statSync(full).isDirectory()) out.push(...publicFiles(full, `${prefix}${name}/`))
    else out.push(`/${prefix}${name}`)
  }
  return out
}

/** Emits sw.js with the list of app-shell files (the build output plus
 * public/) to precache. Never includes anything under /api. */
export function serviceWorker(): Plugin {
  let publicDir = ''
  return {
    name: 'gopher-capital-service-worker',
    apply: 'build',
    configResolved(c) {
      publicDir = c.publicDir
    },
    generateBundle(_opts, bundle) {
      // '/' is the shell; '/index.html' is left out because some servers
      // (Go's FileServer) answer it with a redirect to '/'.
      const files = new Set(['/'])
      for (const f of Object.keys(bundle)) if (!f.endsWith('.map') && f !== 'index.html') files.add(`/${f}`)
      if (publicDir) for (const f of publicFiles(publicDir)) files.add(f)
      const list = [...files].filter((f) => !f.startsWith('/api')).sort()
      const hash = createHash('sha256')
      for (const f of list) {
        hash.update(f)
        const item = bundle[f.slice(1)]
        if (item?.type === 'asset') hash.update(typeof item.source === 'string' ? item.source : Buffer.from(item.source))
      }
      const template = readFileSync(path.resolve(import.meta.dirname, 'sw.template.js'), 'utf8')
      const source = template.replace("'__VERSION__'", JSON.stringify(hash.digest('hex').slice(0, 12))).replace('__PRECACHE__', JSON.stringify(list))
      this.emitFile({ type: 'asset', fileName: 'sw.js', source })
    },
  }
}
