import { createApp } from 'vue'
import { createRouter, createWebHistory } from 'vue-router'
import { createVuetify } from 'vuetify'
import '@mdi/font/css/materialdesignicons.css'
import 'vuetify/styles'
import './style.css'

import App from './App.vue'
import Dashboard from './views/Dashboard.vue'
import Report from './views/Report.vue'
import Schedule from './views/Schedule.vue'
import Workout from './views/Workout.vue'
import Combined from './views/Combined.vue'
import Activities from './views/Activities.vue'
import Readiness from './views/Readiness.vue'
import Goals from './views/Goals.vue'
import Testing from './views/Testing.vue'
import Prs from './views/Prs.vue'
import Wrapped from './views/Wrapped.vue'
import Onboarding from './views/Onboarding.vue'
import Shifts from './views/Shifts.vue'
import Maintenance from './views/Maintenance.vue'
import Fluid from './views/Fluid.vue'
import Nutrition from './views/Nutrition.vue'
import Login from './views/Login.vue'
import Account from './views/Account.vue'
import Admin from './views/Admin.vue'
import { api, me } from './lib/api'

const vuetify = createVuetify({
  theme: {
    defaultTheme: 'dark',
    themes: {
      dark: {
        colors: {
          background: '#111111',
          surface: '#1e1e1e',
          primary: '#4f9cf9',
          secondary: '#8b95a7',
          success: '#3ecf8e',
          warning: '#f5a623',
          error: '#f5595b',
          info: '#4f9cf9',
        },
      },
    },
  },
})

const router = createRouter({
  // Must match vite's base. Without it every route resolves against "/" and
  // navigation 404s once the app is served under a path prefix.
  history: createWebHistory(import.meta.env.BASE_URL),
  routes: [
    { path: '/', redirect: '/dashboard' },
    { path: '/setup', component: Onboarding, name: 'Setup' },
    { path: '/dashboard', component: Dashboard, name: 'Dashboard' },
    { path: '/report', component: Report, name: 'Weekly report' },
    { path: '/schedule', component: Schedule, name: 'Schedule' },
    { path: '/workout', component: Workout, name: 'Workout' },
    { path: '/combined', component: Combined, name: 'Combined' },
    { path: '/activities', component: Activities, name: 'Activities' },
    { path: '/readiness', component: Readiness, name: 'Readiness' },
    { path: '/goals', component: Goals, name: 'Goals' },
    { path: '/testing', component: Testing, name: 'Testing' },
    { path: '/prs', component: Prs, name: 'PRs' },
    { path: '/wrapped', component: Wrapped, name: 'Wrapped' },
    { path: '/shifts', component: Shifts, name: 'Shifts' },
    { path: '/maintenance', component: Maintenance, name: 'Maintenance' },
    { path: '/fluid', component: Fluid, name: 'Fluid' },
    { path: '/nutrition', component: Nutrition, name: 'Nutrition' },
    { path: '/login', component: Login, name: 'Login', meta: { public: true } },
    { path: '/account', component: Account, name: 'Account' },
    { path: '/admin', component: Admin, name: 'Admin' },
    { path: '/:pathMatch(.*)*', redirect: '/dashboard' },
  ],
})

// Everything but the sign-in page needs a session. The first navigation asks
// the server who we are (the cookie is HttpOnly, so only the server knows).
let checked = false
router.beforeEach(async (to) => {
  if (!checked) {
    checked = true
    try { await api.loadMe() } catch { /* treated as signed out */ }
  }
  if (to.meta.public) {
    return me.value && to.name === 'Login' ? '/dashboard' : true
  }
  if (!me.value) return { path: '/login', query: { next: to.fullPath } }
  return true
})

// Opens the app without signal (public/sw.js). Built pages only: in dev it
// would hide changes.
if (import.meta.env.PROD && 'serviceWorker' in navigator) {
  navigator.serviceWorker.register(`${import.meta.env.BASE_URL}sw.js`).catch(() => {})
}

createApp(App).use(router).use(vuetify).mount('#app')
