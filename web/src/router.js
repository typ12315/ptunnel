import { createRouter, createWebHistory } from 'vue-router'
import { reactive } from 'vue'
import api from './api'

const routes = [
  { path: '/login', component: () => import('./views/Login.vue'), meta: { public: true } },
  { path: '/', component: () => import('./views/Dashboard.vue') },
  { path: '/clients', component: () => import('./views/Clients.vue'), meta: { kind: 'agent' } },
  { path: '/user-clients', component: () => import('./views/Clients.vue'), meta: { kind: 'user' } },
  { path: '/proxies', component: () => import('./views/Proxies.vue') },
  { path: '/connections', component: () => import('./views/Connections.vue'), meta: { adminOnly: true } },
  { path: '/sql-audit', component: () => import('./views/SqlAudit.vue'), meta: { adminOnly: true } },
  { path: '/audit', component: () => import('./views/Audit.vue'), meta: { adminOnly: true } },
  { path: '/users', component: () => import('./views/Users.vue'), meta: { adminOnly: true } },
  { path: '/settings', component: () => import('./views/Settings.vue'), meta: { adminOnly: true } }
]

const router = createRouter({ history: createWebHistory(), routes })

export const userState = reactive({ username: '', role: '' })

router.beforeEach(async (to) => {
  if (to.meta.public) return true
  try {
    const { data } = await api.get('/api/auth/me')
    userState.username = data.username
    userState.role = data.role
    // 非管理员访问管理员页面时回到仪表盘（服务端接口另有 403 兜底）
    if (to.meta.adminOnly && data.role !== 'admin') return { path: '/' }
    return true
  } catch (e) {
    return { path: '/login', query: { redirect: to.fullPath } }
  }
})

export default router