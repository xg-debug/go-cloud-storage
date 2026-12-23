const assert = require('node:assert/strict')
const fs = require('node:fs')
const path = require('node:path')
const test = require('node:test')

const myDriveSource = fs.readFileSync(path.join(__dirname, '../src/views/MyDrive.vue'), 'utf8')
const shareViewSource = fs.readFileSync(path.join(__dirname, '../src/views/ShareLink.vue'), 'utf8')
const shareApiSource = fs.readFileSync(path.join(__dirname, '../src/api/share.js'), 'utf8')

test('MyDrive wires batchMoveFiles and batchDeleteFiles with ids array', () => {
  assert.match(myDriveSource, /batchMoveFiles\(moveTarget\.value\.ids/)
  assert.match(myDriveSource, /batchDeleteFiles\(deleteTarget\.value\.ids\)/)
  assert.match(myDriveSource, /moveTarget\.value\s*=\s*\{\s*name:.*ids:\s*selectedIds\.value\.slice\(\)/)
  assert.match(myDriveSource, /markDisabledFolders\(/)
})

test('markDisabledFolders separates current parent from subtree-disabled folders', () => {
  assert.match(
    myDriveSource,
    /function markDisabledFolders\(nodes,\s*selfDisabledSet,\s*subtreeDisabledSet\s*=\s*new Set\(\),\s*parentDisabled\s*=\s*false\)/
  )
  assert.match(myDriveSource, /const inSubtree = parentDisabled \|\| subtreeDisabledSet\.has\(node\.id\)/)
  assert.match(myDriveSource, /const disabled = inSubtree \|\| selfDisabledSet\.has\(node\.id\)/)
  assert.match(myDriveSource, /children:\s*markDisabledFolders\(node\.children,\s*selfDisabledSet,\s*subtreeDisabledSet,\s*inSubtree\)/)
})

test('MyDrive allows sharing folders with folder fileType', () => {
  assert.match(myDriveSource, /fileType:\s*item\.is_dir\s*\?\s*'folder'\s*:\s*getFileType\(extension\)/)
  assert.doesNotMatch(myDriveSource, /暂不支持分享文件夹/)
})

test('ShareLink supports folder browsing, preview, and scoped file downloads', () => {
  assert.match(shareApiSource, /url:\s*`\/s\/\$\{token\}\/files`/)
  assert.match(shareApiSource, /url:\s*`\/s\/\$\{token\}\/preview`/)
  assert.match(shareViewSource, /listSharedFolder\(/)
  assert.match(shareViewSource, /previewSharedFile\(/)
  assert.match(shareViewSource, /handleDownload\(row\.id\)/)
})
