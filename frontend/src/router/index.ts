import { createRouter, createWebHistory } from 'vue-router'
import { useAuthStore } from '../stores/auth'

const routes = [
  {
    path: '/login',
    name: 'login',
    component: () => import('../views/LoginView.vue'),
  },
  {
    path: '/research',
    name: 'research',
    component: () => import('../views/ResearchView.vue'),
  },
  {
    path: '/research/reports/:id',
    name: 'research-report',
    component: () => import('../views/ResearchView.vue'),
    meta: { requiresAuth: true },
  },
  {
    path: '/',
    name: 'documents',
    component: () => import('../views/DocumentsView.vue'),
    meta: { requiresAuth: true },
  },
  {
    path: '/chat',
    name: 'chat',
    component: () => import('../views/ChatView.vue'),
    meta: { requiresAuth: true },
  },
  {
    // The standalone search page was removed: chat answers now show the
    // retrieved passages (with scores) inline.
    path: '/search',
    redirect: '/chat',
  },
  {
    path: '/eval',
    name: 'eval',
    component: () => import('../views/EvalView.vue'),
    meta: { requiresAuth: true },
  },
  {
    path: '/settings',
    name: 'settings',
    component: () => import('../views/SettingsView.vue'),
    meta: { requiresAuth: true },
  },
]

const router = createRouter({
  history: createWebHistory(),
  routes,
})

router.beforeEach((to) => {
  const auth = useAuthStore()
  if (to.meta.requiresAuth && !auth.isAuthenticated) {
    return { name: 'login' }
  }
})

export default router
