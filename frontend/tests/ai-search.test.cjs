const assert = require('node:assert/strict')
const fs = require('node:fs')
const path = require('node:path')
const test = require('node:test')

const apiSource = fs.readFileSync(path.join(__dirname, '../src/api/ai.js'), 'utf8')
const driveSource = fs.readFileSync(path.join(__dirname, '../src/views/MyDrive.vue'), 'utf8')

test('AI search client uses the authenticated gateway and supported MIME filters', () => {
  assert.match(apiSource, /url:\s*['"]\/ai\/search['"]/)
  assert.match(apiSource, /method:\s*['"]post['"]/)
  assert.match(apiSource, /text\/plain/)
  assert.match(apiSource, /text\/markdown/)
  assert.match(apiSource, /silentError:\s*true/)
})

test('drive exposes explicit AI and file-name search modes with safe fallback copy', () => {
  assert.match(driveSource, /使用 AI 搜内容/)
  assert.match(driveSource, /切换文件名搜索/)
  assert.match(driveSource, /AI 服务尚未配置完成或正在启动/)
  assert.match(driveSource, /结果仅来自你的文件/)
  assert.match(driveSource, /performAISearch/)
})

test('AI result preview uses the existing file preview flow', () => {
  assert.match(driveSource, /handlePreview\(\{ id: result\.fileId, name: result\.fileName/)
})

test('supported text files expose index status, polling and manual reindex', () => {
  assert.match(apiSource, /\/ai\/files\/\$\{encodeURIComponent\(fileId\)\}\/status/)
  assert.match(apiSource, /\/ai\/files\/\$\{encodeURIComponent\(fileId\)\}\/reindex/)
  assert.match(driveSource, /selectedFileAIEligible/)
  assert.match(driveSource, /AI 索引任务已提交/)
  assert.match(driveSource, /scheduleAIIndexPoll/)
})
