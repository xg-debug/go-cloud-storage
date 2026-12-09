import request from '@/utils/request'

export const AI_SUPPORTED_EXTENSIONS = ['txt', 'md', 'markdown', 'pdf', 'docx']

export const AI_SUPPORTED_MIME_TYPES = [
  'text/plain',
  'text/markdown',
  'application/pdf',
  'application/vnd.openxmlformats-officedocument.wordprocessingml.document'
]

/**
 * 在当前用户已经完成索引的文档中执行语义搜索。
 */
export const semanticSearch = ({
  query,
  limit = 10,
  mimeTypes = AI_SUPPORTED_MIME_TYPES,
  extensions = [],
  folderId = ''
}) => {
  const data = { query, limit }
  if (Array.isArray(extensions) && extensions.length > 0) {
    data.extensions = extensions
  } else if (Array.isArray(mimeTypes) && mimeTypes.length > 0) {
    data.mimeTypes = mimeTypes
  }
  const trimmedFolderId = String(folderId || '').trim()
  if (trimmedFolderId) {
    data.folderId = trimmedFolderId
  }
  return request({
    url: '/ai/search',
    method: 'post',
    data,
    silentError: true
  })
}

export const getAIIndexStatus = (fileId) => {
  return request({
    url: `/ai/files/${encodeURIComponent(fileId)}/status`,
    method: 'get',
    silentError: true
  })
}

export const reindexAIFile = (fileId) => {
  return request({
    url: `/ai/files/${encodeURIComponent(fileId)}/reindex`,
    method: 'post',
    silentError: true
  })
}

export const reindexMissingAIFiles = () => {
  return request({
    url: '/ai/reindex-missing',
    method: 'post',
    silentError: true
  })
}

export const getAIFileSummary = (fileId) => {
  return request({
    url: `/ai/files/${encodeURIComponent(fileId)}/summary`,
    method: 'get',
    silentError: true
  })
}

export const generateAIFileSummary = (fileId, { force = false } = {}) => {
  return request({
    url: `/ai/files/${encodeURIComponent(fileId)}/summary`,
    method: 'post',
    data: { force },
    silentError: true
  })
}
