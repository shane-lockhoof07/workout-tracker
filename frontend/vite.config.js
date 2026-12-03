import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'
import vuetify from 'vite-plugin-vuetify'

export default defineConfig({
  plugins: [vue(), vuetify({ autoImport: true })],
  // Served under /workouts/ so it can share a hostname with the other apps
  // behind the ingress. Without this the SPA boots with a base of "/" and
  // every in-app link breaks.
  base: "/workouts/",
  server: {
    port: 5173,
    // The API runs in its own container; in docker-compose it is reachable as
    // `api`, and from a browser on the host as localhost:8080.
    proxy: {
      // The browser calls /workouts/_api/… — the underscore exists because
      // another app's ingress already owns /api on this hostname, and nginx
      // rewrites it in production. Dev has to do the same rewrite or every
      // request resolves to the SPA's own index.html and each page boots with
      // HTML where it expected JSON.
      '/workouts/_api': {
        target: process.env.API_URL || 'http://api:8080',
        changeOrigin: true,
        rewrite: (p) => p.replace(/^\/workouts\/_api/, '/api'),
      },
      // Two entries because the app now runs under /workouts/ in dev as well
      // as production — nginx does this rewrite in production, so dev has to
      // match or the API path differs between the two.
      '/workouts/api': {
        target: process.env.API_URL || 'http://api:8080',
        changeOrigin: true,
        rewrite: (p) => p.replace(/^\/workouts/, ''),
      },
      '/api': {
        target: process.env.API_URL || 'http://api:8080',
        changeOrigin: true,
      },
    },
  },
})
