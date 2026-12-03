<script setup>
import { onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api, errorText } from '../lib/api'

const route = useRoute()
const router = useRouter()
const username = ref('')
const password = ref('')
const busy = ref(false)
const error = ref('')
// In the public demo the server publishes the demo accounts and password.
const demo = ref(null)
onMounted(() => { api.health().then(h => { demo.value = h.demo || null }).catch(() => {}) })
function useDemo(name) {
  username.value = name
  password.value = demo.value.password
}

async function submit() {
  if (!username.value || !password.value) return
  busy.value = true
  error.value = ''
  try {
    await api.login(username.value.trim(), password.value)
    password.value = ''
    // Only an in-app path: never follow a redirect to another site.
    const next = typeof route.query.next === 'string' && route.query.next.startsWith('/') &&
      !route.query.next.startsWith('//') ? route.query.next : '/dashboard'
    router.replace(next)
  } catch (e) {
    error.value = errorText(e, 'Could not sign in')
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <div class="d-flex align-center justify-center login-page pa-4">
    <v-card class="pa-6 login-card" color="surface" border>
      <div class="d-flex align-center ga-2 mb-5">
        <v-icon icon="mdi-lightning-bolt" color="primary" />
        <span class="text-h6">Workout Tracker</span>
      </div>
      <v-alert v-if="demo" type="info" variant="tonal" density="compact" class="mb-4">
        A demo on generated data. Sign in as
        <template v-for="(n, i) in demo.accounts" :key="n">
          <a href="#" @click.prevent="useDemo(n)">{{ n }}</a>{{ i < demo.accounts.length - 1 ? ' or ' : '' }}
        </template>
        with the password <code>{{ demo.password }}</code>.
      </v-alert>
      <form @submit.prevent="submit">
        <v-text-field
          v-model="username" label="Username" variant="outlined" density="comfortable"
          autocomplete="username" autocapitalize="none" spellcheck="false" autofocus
        />
        <v-text-field
          v-model="password" label="Password" type="password" variant="outlined"
          density="comfortable" autocomplete="current-password"
        />
        <v-alert v-if="error" type="error" variant="tonal" density="compact" class="mb-4">
          {{ error }}
        </v-alert>
        <v-btn
          type="submit" color="primary" variant="flat" block size="large"
          :loading="busy" :disabled="!username || !password"
        >Sign in</v-btn>
      </form>
    </v-card>
  </div>
</template>

<style scoped>
.login-page { min-height: 100vh; }
.login-card { width: 100%; max-width: 380px; }
</style>
