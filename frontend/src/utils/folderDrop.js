/**
 * Pure utilities for extracting files and preserving relative directory paths
 * from drag-and-drop DataTransfer objects and <input webkitdirectory> FileLists.
 */

export function normalizeRelativeDir(rawPath) {
  const cleaned = String(rawPath || '').replace(/\\/g, '/').trim()
  if (!cleaned) return ''
  const parts = cleaned.split('/').map(s => s.trim()).filter(Boolean)
  const safe = []
  for (const part of parts) {
    if (part === '.' || part === '..') {
      throw new Error('非法的文件夹路径')
    }
    safe.push(part)
  }
  return safe.join('/')
}

function parentDirOf(relativePath) {
  const cleaned = String(relativePath || '').replace(/\\/g, '/').replace(/^\/+/, '')
  const idx = cleaned.lastIndexOf('/')
  if (idx <= 0) return ''
  return normalizeRelativeDir(cleaned.slice(0, idx))
}

export function extractInputEntries(fileList) {
  const entries = []
  for (const file of Array.from(fileList || [])) {
    if (!file || !file.name) continue
    const rel = String(file.webkitRelativePath || file.name).replace(/\\/g, '/').replace(/^\/+/, '')
    const dirPath = parentDirOf(rel)
    entries.push({ file, relativePath: rel || file.name, dirPath })
  }
  return entries
}

function readAllDirectoryEntries(reader) {
  return new Promise((resolve, reject) => {
    const all = []
    const readBatch = () => {
      reader.readEntries(batch => {
        if (!batch.length) {
          resolve(all)
          return
        }
        all.push(...batch)
        readBatch()
      }, reject)
    }
    readBatch()
  })
}

function readEntryFile(entry) {
  return new Promise((resolve, reject) => {
    entry.file(resolve, reject)
  })
}

async function traverseEntry(entry, prefix, output) {
  if (!entry) return
  if (entry.isFile) {
    const file = await readEntryFile(entry)
    if (!file) return
    const rel = prefix ? `${prefix}/${entry.name}` : entry.name
    output.push({ file, relativePath: rel, dirPath: normalizeRelativeDir(prefix) })
    return
  }
  if (entry.isDirectory) {
    const reader = entry.createReader()
    const children = await readAllDirectoryEntries(reader)
    const nextPrefix = prefix ? `${prefix}/${entry.name}` : entry.name
    for (const child of children) {
      await traverseEntry(child, nextPrefix, output)
    }
  }
}

export async function extractDroppedEntries(dataTransfer) {
  if (!dataTransfer) return []
  const items = Array.from(dataTransfer.items || [])
  const hasEntries = items.length > 0 && typeof items[0].webkitGetAsEntry === 'function'
  if (hasEntries) {
    const output = []
    for (const item of items) {
      const entry = item.webkitGetAsEntry()
      if (entry) {
        await traverseEntry(entry, '', output)
      }
    }
    if (output.length > 0) return output
  }
  return extractInputEntries(dataTransfer.files || [])
}

export function collectUniqueDirPaths(entries) {
  const set = new Set()
  for (const item of entries || []) {
    if (item && item.dirPath) {
      set.add(item.dirPath)
    }
  }
  return Array.from(set).sort((a, b) => {
    const depthDiff = a.split('/').length - b.split('/').length
    return depthDiff !== 0 ? depthDiff : a.localeCompare(b)
  })
}
