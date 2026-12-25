#!/usr/bin/env node
/**
 * Verifies that all production frontend (package-lock.json) and backend (go.mod)
 * third-party dependencies use permissive OSI-approved licenses on the allow-list.
 */
import { execFileSync } from 'node:child_process'
import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

const __dirname = path.dirname(fileURLToPath(import.meta.url))
const repoRoot = path.resolve(__dirname, '..')

const ALLOWED_LICENSES = new Set([
  'MIT',
  'Apache-2.0',
  'BSD-2-Clause',
  'BSD-3-Clause',
  'ISC',
  'MPL-2.0',
  '0BSD',
  'CC0-1.0',
  'Unlicense',
  'BlueOak-1.0.0',
  'CC-BY-4.0',
  'Python-2.0',
  'Zlib',
])

function isAllowedExpression(expr) {
  if (!expr || typeof expr !== 'string') return false
  const cleaned = expr.trim().replace(/^\(+|\)+$/g, '').trim()
  if (ALLOWED_LICENSES.has(cleaned)) return true

  // Handle simple SPDX OR expressions: allowed if any branch is allowed.
  if (cleaned.includes(' OR ')) {
    return cleaned.split(' OR ').some((part) => isAllowedExpression(part))
  }
  // Handle simple SPDX AND expressions: allowed only if every branch is allowed.
  if (cleaned.includes(' AND ')) {
    return cleaned.split(' AND ').every((part) => isAllowedExpression(part))
  }
  return false
}

function checkFrontend() {
  const lockPath = path.join(repoRoot, 'frontend', 'package-lock.json')
  const lock = JSON.parse(fs.readFileSync(lockPath, 'utf8'))
  const packages = lock.packages ?? {}

  let checked = 0
  const failures = []

  for (const [pkgPath, meta] of Object.entries(packages)) {
    if (!pkgPath.startsWith('node_modules/') || meta.dev) continue
    checked++
    let license = meta.license
    if (!license) {
      const pkgJsonPath = path.join(repoRoot, 'frontend', pkgPath, 'package.json')
      if (fs.existsSync(pkgJsonPath)) {
        const pkgJson = JSON.parse(fs.readFileSync(pkgJsonPath, 'utf8'))
        license = typeof pkgJson.license === 'string' ? pkgJson.license : pkgJson.license?.type
      }
    }
    if (!isAllowedExpression(license)) {
      failures.push(`frontend ${pkgPath}@${meta.version ?? '?'}: license=${license ?? 'UNKNOWN'}`)
    }
  }

  return { checked, failures }
}

function detectGoLicenseFromDir(dir) {
  if (!dir || !fs.existsSync(dir)) return null
  const entries = fs.readdirSync(dir)
  const licenseFiles = entries.filter((f) => /^(LICENSE|LICENCE|COPYING|UNLICENSE)/i.test(f))
  for (const file of licenseFiles) {
    const full = path.join(dir, file)
    if (!fs.statSync(full).isFile()) continue
    const text = fs.readFileSync(full, 'utf8')
    const detected = classifyLicenseText(text)
    if (detected) return detected
  }
  return null
}

function classifyLicenseText(text) {
  const t = text.replace(/\s+/g, ' ')
  if (/Apache License\s*,?\s*Version 2\.0/i.test(t) || /apache\.org\/licenses\/LICENSE-2\.0/i.test(t)) {
    return 'Apache-2.0'
  }
  if (/Permission is hereby granted, free of charge/i.test(t) && /MIT License|without restriction/i.test(t)) {
    return 'MIT'
  }
  if (/Mozilla Public License\s*,?\s*v\.?\s*2\.0/i.test(t) || /MPL-2\.0/i.test(t)) {
    return 'MPL-2.0'
  }
  if (/Redistribution and use in source and binary forms/i.test(t)) {
    if (/Neither the name of|names of its contributors may be used to endorse/i.test(t)) {
      return 'BSD-3-Clause'
    }
    return 'BSD-2-Clause'
  }
  if (/Permission to use, copy, modify, and\/or distribute this software/i.test(t)) {
    return 'ISC'
  }
  if (/This is free and unencumbered software released into the public domain/i.test(t)) {
    return 'Unlicense'
  }
  if (/CC0 1\.0 Universal/i.test(t)) {
    return 'CC0-1.0'
  }
  return null
}

function parseConcatenatedJSON(output) {
  const items = []
  let depth = 0
  let start = -1
  let inString = false
  let escaped = false
  for (let i = 0; i < output.length; i++) {
    const ch = output[i]
    if (inString) {
      if (escaped) {
        escaped = false
      } else if (ch === '\\') {
        escaped = true
      } else if (ch === '"') {
        inString = false
      }
      continue
    }
    if (ch === '"') {
      inString = true
    } else if (ch === '{') {
      if (depth === 0) start = i
      depth++
    } else if (ch === '}') {
      depth--
      if (depth === 0 && start !== -1) {
        items.push(JSON.parse(output.slice(start, i + 1)))
        start = -1
      }
    }
  }
  return items
}

function checkBackend() {
  const backendDir = path.join(repoRoot, 'backend')
  // Ensure module cache has directories populated for license file inspection.
  execFileSync('go', ['mod', 'download'], { cwd: backendDir, stdio: 'ignore' })
  const goModRaw = execFileSync('go', ['mod', 'edit', '-json'], {
    cwd: backendDir,
    encoding: 'utf8',
  })
  const goMod = JSON.parse(goModRaw)
  const requiredPaths = (goMod.Require ?? []).map((r) => r.Path)
  if (requiredPaths.length === 0) {
    return { checked: 0, failures: [] }
  }
  const raw = execFileSync('go', ['list', '-m', '-json', ...requiredPaths], {
    cwd: backendDir,
    encoding: 'utf8',
    maxBuffer: 16 * 1024 * 1024,
  })
  const modules = parseConcatenatedJSON(raw)

  let checked = 0
  const failures = []

  for (const mod of modules) {
    if (mod.Main) continue
    checked++
    if (!mod.Dir) {
      failures.push(`backend ${mod.Path}@${mod.Version ?? '?'}: unresolved local module directory`)
      continue
    }
    const detected = detectGoLicenseFromDir(mod.Dir)
    if (!isAllowedExpression(detected)) {
      failures.push(`backend ${mod.Path}@${mod.Version ?? '?'}: license=${detected ?? 'UNKNOWN'} (dir=${mod.Dir})`)
    }
  }

  return { checked, failures }
}

const frontend = checkFrontend()
const backend = checkBackend()
const allFailures = [...frontend.failures, ...backend.failures]

console.log(`License check: frontend=${frontend.checked} prod packages, backend=${backend.checked} Go modules`)
if (allFailures.length > 0) {
  console.error('Disallowed or unrecognized third-party licenses:')
  for (const f of allFailures) {
    console.error(`  - ${f}`)
  }
  process.exit(1)
}
console.log('All third-party dependency licenses are on the permissive allow-list.')
