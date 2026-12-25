import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { defineConfig, type Plugin } from 'vite'
import react from '@vitejs/plugin-react'

const __dirname = path.dirname(fileURLToPath(import.meta.url))

interface LockPackage {
  version?: string
  license?: string
  dev?: boolean
  optional?: boolean
}

function readLicenseText(pkgDir: string): string {
  const candidates = ['LICENSE', 'LICENSE.md', 'LICENSE.txt', 'license', 'license.md', 'COPYING']
  for (const name of candidates) {
    const filePath = path.join(pkgDir, name)
    if (fs.existsSync(filePath) && fs.statSync(filePath).isFile()) {
      return fs.readFileSync(filePath, 'utf8').trim()
    }
  }
  return ''
}

function thirdPartyLicensesPlugin(): Plugin {
  return {
    name: 'third-party-licenses',
    apply: 'build',
    generateBundle() {
      const lockPath = path.join(__dirname, 'package-lock.json')
      if (!fs.existsSync(lockPath)) {
        return
      }
      const lock = JSON.parse(fs.readFileSync(lockPath, 'utf8')) as {
        packages?: Record<string, LockPackage>
      }
      const packages = lock.packages ?? {}
      const entries: string[] = [
        'Third-Party Open Source Licenses',
        '================================',
        '',
      ]

      const seen = new Set<string>()
      for (const [pkgPath, meta] of Object.entries(packages).sort(([a], [b]) => a.localeCompare(b))) {
        if (!pkgPath.startsWith('node_modules/') || meta.dev) {
          continue
        }
        const name = pkgPath.slice('node_modules/'.length).replace(/.*node_modules\//, '')
        const key = `${name}@${meta.version ?? 'unknown'}`
        if (seen.has(key)) {
          continue
        }
        seen.add(key)

        const license = meta.license ?? 'UNKNOWN'
        const text = readLicenseText(path.join(__dirname, pkgPath))
        entries.push(`Package: ${name}`)
        entries.push(`Version: ${meta.version ?? 'unknown'}`)
        entries.push(`License: ${license}`)
        if (text) {
          entries.push('')
          entries.push(text)
        }
        entries.push('')
        entries.push('------------------------------------------------------------------------')
        entries.push('')
      }

      this.emitFile({
        type: 'asset',
        fileName: 'THIRD-PARTY-LICENSES.txt',
        source: entries.join('\n'),
      })
    },
  }
}

// https://vite.dev/config/
export default defineConfig({
  plugins: [react(), thirdPartyLicensesPlugin()],
})
