import { readFileSync, readdirSync, writeFileSync } from 'node:fs'

const dir = new URL('../docs/product-requirements/', import.meta.url)
const lines = ['# Requirements index', '', 'Regenerate with `node scripts/generate-requirements-index.mjs`.', '']
const ids = new Set()
for (const name of readdirSync(dir).filter(f => /^\d{3}-.*\.md$/.test(f)).sort()) {
  const source = readFileSync(new URL(name, dir), 'utf8').split('\n')
  lines.push('## [' + source[0].replace(/^# /, '') + '](' + name + ')', '')
  const sections = new Map()
  let section = ''
  for (const line of source) {
    if (/^##+ /.test(line)) section = line.replace(/^#+ /, '')
    const id = line.match(/^\*\*\[(LL-\d+-R\d+)\]\*\*/)?.[1]
    if (!id) continue
    if (!section || ids.has(id)) throw new Error('Missing section or duplicate ID for ' + id)
    ids.add(id)
    if (!sections.has(section)) sections.set(section, [])
    sections.get(section).push(id)
  }
  for (const [title, entries] of sections) {
    const anchor = title.toLowerCase().replace(/[^a-z0-9 -]/g, '').replaceAll(' ', '-')
    lines.push('- [' + title + '](' + name + '#' + anchor + ') — ' + entries.join(', '))
  }
  lines.push('')
}
writeFileSync(new URL('REQUIREMENTS-INDEX.md', dir), lines.join('\n'))
