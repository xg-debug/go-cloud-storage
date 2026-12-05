import request from '@/utils/request'

/**
 * 在当前用户已经完成索引的文本文档中执行语义搜索。
 */
export const semanticSearch = ({ query, limit = 10, mimeTypes = ['text/plain', 'text/markdown'] }) => {
  return request({
    url: '/ai/search',
    method: 'post',
    data: { query, limit, mimeTypes },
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
