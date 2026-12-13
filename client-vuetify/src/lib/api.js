import axios from 'axios'
import Cookies from 'js-cookie'

// 默认使用相对地址 /api：与页面同源，由 Web 服务器转发给后端（开发时由 Vite 代理转发）。
// 仅当浏览器需要直连独立部署的后端时，才通过 VITE_API_URL 指定完整地址
const apiBaseUrl = import.meta.env.VITE_API_URL || '/api'

const api = axios.create({
  baseURL: apiBaseUrl,
  timeout: 30000,
})

api.interceptors.request.use((config) => {
  const token = Cookies.get('token')
  if (token) {
    config.headers.Authorization = `Bearer ${token}`
  }
  return config
})

api.interceptors.response.use(
  (response) => response,
  (error) => {
    const status = error.response?.status
    const url = error.config?.url || ''
    if (status === 401 && !url.includes('/login') && !url.includes('/register')) {
      Cookies.remove('token')
      Cookies.remove('user')
      const current = window.location.pathname + window.location.search
      if (window.location.pathname !== '/login') {
        window.location.href = `/login?redirect=${encodeURIComponent(current)}&reason=unauthorized`
      }
    }
    return Promise.reject(error)
  }
)

// 文件接口的基础地址；相对路径补全为绝对 URL（分享外链需要完整域名）
const filesBaseUrl = () => {
  const base = apiBaseUrl.replace(/\/$/, '')
  const absBase = base.startsWith('/') ? window.location.origin + base : base
  return `${absBase}/files`
}

export const buildUploadedFileUrl = (path) => {
  const normalizedPath = String(path || '')
    .split('/')
    .filter(Boolean)
    .map(segment => encodeURIComponent(segment))
    .join('/')

  if (!normalizedPath) return ''

  return `${filesBaseUrl()}/${normalizedPath}`
}

// 缩略图地址（长边 800 像素，用于列表页；服务端未生成缩略图时返回原图）
export const buildThumbUrl = (path) => {
  const filename = String(path || '').split('/').filter(Boolean).pop()
  if (!filename) return ''

  return `${filesBaseUrl()}/thumbs/${encodeURIComponent(filename)}`
}

export default api
