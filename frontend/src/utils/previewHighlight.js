export function escapeHtml(value) {
  return String(value || '')
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&#39;')
}

export function extractHighlightTokens(query) {
  const lower = String(query || '').toLowerCase().trim()
  if (!lower) return []
  const seen = new Set()
  const tokens = []
  const add = tok => {
    if (!tok || seen.has(tok)) return
    seen.add(tok)
    tokens.push(tok)
  }
  const segments = lower.split(/[^a-z0-9\u4e00-\u9fff]+/i).filter(Boolean)
  for (const seg of segments) {
    if (/^[a-z0-9]+$/i.test(seg)) {
      if (seg.length >= 2) add(seg)
    } else if (/^[\u4e00-\u9fff]+$/.test(seg)) {
      if (seg.length >= 2 && seg.length <= 6) add(seg)
      for (let i = 0; i <= seg.length - 2; i++) {
        add(seg.slice(i, i + 2))
      }
    } else if (seg.length >= 2) {
      add(seg)
    }
  }
  return tokens.sort((a, b) => b.length - a.length).slice(0, 14)
}

export function extractMatchProbes(matchText) {
  const normalized = String(matchText || '').replace(/\s+/g, ' ').trim()
  if (!normalized) return []
  const seen = new Set()
  const probes = []
  const addProbe = value => {
    const clean = String(value || '').trim()
    if (clean.length < 4 || seen.has(clean.toLowerCase())) return
    seen.add(clean.toLowerCase())
    probes.push(clean)
  }

  const clauses = normalized
    .split(/[。！？；.!?\n]+/)
    .map(part => part.trim())
    .filter(part => part.length >= 4)

  for (const clause of clauses) {
    if (clause.length <= 28) {
      addProbe(clause)
    } else {
      addProbe(clause.slice(0, 28))
      const mid = Math.floor(clause.length / 2)
      addProbe(clause.slice(Math.max(0, mid - 12), Math.min(clause.length, mid + 14)))
    }
    if (probes.length >= 6) break
  }

  if (!probes.length && normalized.length >= 4) {
    addProbe(normalized.slice(0, Math.min(28, normalized.length)))
  }
  if (!probes.length) {
    for (const tok of extractHighlightTokens(normalized)) {
      addProbe(tok)
      if (probes.length >= 6) break
    }
  }
  return probes
}

function collectTokenRanges(text, tokens) {
  const lowerText = String(text || '').toLowerCase()
  const ranges = []
  for (const tok of tokens) {
    const needle = String(tok || '').toLowerCase()
    if (!needle) continue
    let pos = 0
    while (pos < lowerText.length) {
      const found = lowerText.indexOf(needle, pos)
      if (found < 0) break
      ranges.push([found, found + needle.length])
      pos = found + needle.length
    }
  }
  ranges.sort((a, b) => a[0] - b[0] || b[1] - a[1])
  const merged = []
  for (const [s, e] of ranges) {
    if (!merged.length || s > merged[merged.length - 1][1]) {
      merged.push([s, e])
    } else if (e > merged[merged.length - 1][1]) {
      merged[merged.length - 1][1] = e
    }
  }
  return merged
}

function findChunkAnchorOffset(text, matchText) {
  const source = String(text || '')
  const lowerSource = source.toLowerCase()
  const probes = extractMatchProbes(matchText)
  for (const probe of probes) {
    const idx = lowerSource.indexOf(probe.toLowerCase())
    if (idx >= 0) return idx
  }
  const cleanMatch = String(matchText || '').replace(/\s+/g, ' ').trim().toLowerCase()
  if (cleanMatch.length >= 6) {
    const slice = cleanMatch.slice(0, Math.min(18, cleanMatch.length))
    const idx = lowerSource.indexOf(slice)
    if (idx >= 0) return idx
  }
  return -1
}

export function findHighlightRanges(text, query, matchText = '') {
  const source = String(text || '')
  if (!source) return { ranges: [], anchorIndex: 0 }

  let ranges = collectTokenRanges(source, extractHighlightTokens(query))
  if (!ranges.length && matchText) {
    const probes = extractMatchProbes(matchText)
    ranges = collectTokenRanges(source, probes)
    if (!ranges.length) {
      ranges = collectTokenRanges(source, extractHighlightTokens(matchText))
    }
  }
  if (!ranges.length) return { ranges: [], anchorIndex: 0 }

  let anchorIndex = 0
  const anchorOffset = findChunkAnchorOffset(source, matchText)
  if (anchorOffset >= 0) {
    const insideIdx = ranges.findIndex(([s, e]) => e >= anchorOffset && s <= anchorOffset + 280)
    if (insideIdx >= 0) {
      anchorIndex = insideIdx
    } else {
      let bestDist = Infinity
      for (let i = 0; i < ranges.length; i++) {
        const dist = Math.abs(ranges[i][0] - anchorOffset)
        if (dist < bestDist) {
          bestDist = dist
          anchorIndex = i
        }
      }
    }
  }
  return { ranges, anchorIndex }
}

export function buildHighlightedSnippet(text, query, maxLen = 180) {
  const clean = String(text || '').replace(/\s+/g, ' ').trim()
  if (!clean) return ''
  const tokens = extractHighlightTokens(query)
  const lowerClean = clean.toLowerCase()

  let anchor = -1
  for (const tok of tokens) {
    const idx = lowerClean.indexOf(tok)
    if (idx >= 0 && (anchor < 0 || idx < anchor)) {
      anchor = idx
    }
  }
  let start = 0
  if (anchor > 0 && clean.length > maxLen) {
    start = Math.max(0, anchor - Math.floor(maxLen * 0.28))
    if (start > 0) {
      const boundary = clean.slice(start, Math.min(clean.length, start + 24)).search(/[。！？；，、,.!?\s]/)
      if (boundary > 0 && boundary < 20) start += boundary + 1
    }
  }
  const end = Math.min(clean.length, start + maxLen)
  const slice = clean.slice(start, end)
  const merged = collectTokenRanges(slice, tokens)

  let html = start > 0 ? '…' : ''
  let cursor = 0
  for (const [s, e] of merged) {
    if (s > cursor) html += escapeHtml(slice.slice(cursor, s))
    html += `<mark class="ai-hl">${escapeHtml(slice.slice(s, e))}</mark>`
    cursor = e
  }
  if (cursor < slice.length) html += escapeHtml(slice.slice(cursor))
  if (end < clean.length) html += '…'
  return html
}

export function buildHighlightedPlainText(text, query, matchText = '') {
  const source = String(text || '')
  if (!source) return { html: '', hitCount: 0, initialHitIndex: 0 }
  const { ranges, anchorIndex } = findHighlightRanges(source, query, matchText)
  if (!ranges.length) {
    return { html: escapeHtml(source), hitCount: 0, initialHitIndex: 0 }
  }

  let html = ''
  let cursor = 0
  for (let i = 0; i < ranges.length; i++) {
    const [s, e] = ranges[i]
    if (s > cursor) html += escapeHtml(source.slice(cursor, s))
    const activeCls = i === anchorIndex ? ' is-active' : ''
    html += `<mark class="ai-preview-mark${activeCls}" data-hit-index="${i}">${escapeHtml(source.slice(s, e))}</mark>`
    cursor = e
  }
  if (cursor < source.length) html += escapeHtml(source.slice(cursor))
  return { html, hitCount: ranges.length, initialHitIndex: anchorIndex }
}
