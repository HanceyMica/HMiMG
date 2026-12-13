import { defineStore } from 'pinia'
import Cookies from 'js-cookie'

const cookieOptions = () => ({
  // JWT 有效期为 24 小时，Cookie 过期不得超过令牌有效期，
  // 否则会出现"界面显示已登录但请求全部 401"的假登录状态
  expires: 1,
  sameSite: 'lax',
  secure: window.location.protocol === 'https:',
})

export const useUserStore = defineStore('user', {
  state: () => ({
    user: Cookies.get('user') ? JSON.parse(Cookies.get('user')) : null,
    token: Cookies.get('token') || null,
  }),
  actions: {
    setUser(user, token) {
      this.user = user
      this.token = token
      if (token) {
        Cookies.set('token', token, cookieOptions())
      }
      if (user) {
        Cookies.set('user', JSON.stringify(user), cookieOptions())
      }
    },
    logout() {
      this.user = null
      this.token = null
      Cookies.remove('token')
      Cookies.remove('user')
    },
  },
})
