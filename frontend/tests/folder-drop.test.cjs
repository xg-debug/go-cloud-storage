const assert = require('node:assert/strict')
const path = require('node:path')
const test = require('node:test')

async function loadFolderDrop() {
  return import('file://' + path.join(__dirname, '../src/utils/folderDrop.js'))
}

test('normalizeRelativeDir cleans separators and rejects traversal', async () => {
  const { normalizeRelativeDir } = await loadFolderDrop()
  assert.equal(normalizeRelativeDir('Photos\\2026/Summer/'), 'Photos/2026/Summer')
  assert.equal(normalizeRelativeDir(''), '')
  assert.throws(() => normalizeRelativeDir('Photos/../Secrets'))
})

test('extractInputEntries preserves webkitRelativePath hierarchy', async () => {
  const { extractInputEntries, collectUniqueDirPaths } = await loadFolderDrop()
  const files = [
    { name: 'a.jpg', size: 10, webkitRelativePath: 'Trip/2026/a.jpg' },
    { name: 'b.jpg', size: 20, webkitRelativePath: 'Trip/2026/Day1/b.jpg' },
    { name: 'c.txt', size: 5, webkitRelativePath: '' }
  ]
  const entries = extractInputEntries(files)
  assert.equal(entries.length, 3)
  assert.equal(entries[0].dirPath, 'Trip/2026')
  assert.equal(entries[1].dirPath, 'Trip/2026/Day1')
  assert.equal(entries[2].dirPath, '')
  assert.deepEqual(collectUniqueDirPaths(entries), ['Trip/2026', 'Trip/2026/Day1'])
})

test('extractDroppedEntries falls back cleanly to dataTransfer.files', async () => {
  const { extractDroppedEntries } = await loadFolderDrop()
  const entries = await extractDroppedEntries({
    items: [],
    files: [{ name: 'solo.pdf', size: 42 }]
  })
  assert.equal(entries.length, 1)
  assert.equal(entries[0].relativePath, 'solo.pdf')
  assert.equal(entries[0].dirPath, '')
})
