const assert = require('node:assert/strict')
const test = require('node:test')

test('previewHighlight escapes XSS payloads in snippets and plain text', async () => {
  const { buildHighlightedSnippet, buildHighlightedPlainText } = await import('../src/utils/previewHighlight.js')

  const xss = '<script>alert("xss")</script> 上传方案设计'
  const snippetHtml = buildHighlightedSnippet(xss, '上传方案', 180)
  assert.doesNotMatch(snippetHtml, /<script>/i)
  assert.match(snippetHtml, /&lt;script&gt;/)
  assert.match(snippetHtml, /<mark class="ai-hl">上传方案<\/mark>/)

  const plainRes = buildHighlightedPlainText(xss, '上传方案', '')
  assert.doesNotMatch(plainRes.html, /<script>/i)
  assert.match(plainRes.html, /&lt;script&gt;/)
  assert.equal(plainRes.hitCount, 1)
  assert.match(plainRes.html, /<mark class="ai-preview-mark is-active" data-hit-index="0">上传方案<\/mark>/)
})

test('previewHighlight handles CJK+ASCII tokens, merges overlaps and falls back to semantic matchText', async () => {
  const { findHighlightRanges, buildHighlightedPlainText } = await import('../src/utils/previewHighlight.js')

  const doc = '第一段讨论对象存储架构。第二段详细说明 CloudBox 分片上传重试机制与断点续传流程。'
  const direct = findHighlightRanges(doc, 'CloudBox 上传重试', '')
  assert.ok(direct.ranges.length >= 2)

  // Pure semantic match where literal query words are absent from the document text
  const semantic = buildHighlightedPlainText(doc, '如何避免大文件传输中断', '分片上传重试机制与断点续传流程。')
  assert.ok(semantic.hitCount >= 1)
  assert.match(semantic.html, /<mark class="ai-preview-mark is-active"/)
})

test('previewHighlight anchors initial hit near the matched chunk rather than earlier occurrences', async () => {
  const { buildHighlightedPlainText } = await import('../src/utils/previewHighlight.js')

  const doc = [
    '前言部分提到了安全策略，但这里只是背景说明。',
    '中间章节介绍了常规存储配额与用户管理。',
    '核心章节：零信任网关签发临时凭证并执行严格租户隔离与安全审计。'
  ].join('\n')

  const res = buildHighlightedPlainText(doc, '安全', '零信任网关签发临时凭证并执行严格租户隔离与安全审计。')
  assert.equal(res.hitCount, 2)
  assert.equal(res.initialHitIndex, 1)
  assert.match(res.html, /data-hit-index="1"/)
})
