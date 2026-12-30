<script setup>
import { onBeforeUnmount, onMounted, ref } from 'vue'

// Reads a product's barcode with the camera. The pictures stay on the phone.
//
// iPhones have no barcode reader of their own for pages, so one comes with the
// app (zxing-wasm), loaded only when this opens and only from our own server.
const emit = defineEmits(['code'])

const video = ref(null)
const problem = ref('')
const typed = ref('')
let stream = null
let stopped = false

onMounted(async () => {
  if (!navigator.mediaDevices?.getUserMedia) {
    problem.value = 'The camera needs a secure (https) address. Type the number instead.'
    return
  }
  try {
    const [reader, wasm, s] = await Promise.all([
      import('zxing-wasm/reader'),
      import('zxing-wasm/reader/zxing_reader.wasm?url'),
      navigator.mediaDevices.getUserMedia({ video: { facingMode: 'environment', width: { ideal: 1280 } } }),
    ])
    stream = s
    if (stopped) return stop()
    reader.prepareZXingModule({ overrides: { locateFile: () => wasm.default } })
    video.value.srcObject = s
    await video.value.play()
    look(reader)
  } catch (e) {
    stop()
    problem.value = e?.name === 'NotAllowedError'
      ? 'The camera is not allowed for this site. Allow it in the browser, or type the number.'
      : 'The camera could not be used. Type the number instead.'
  }
})

async function look(reader) {
  const canvas = document.createElement('canvas')
  const ctx = canvas.getContext('2d', { willReadFrequently: true })
  while (!stopped) {
    const v = video.value
    if (v?.videoWidth) {
      canvas.width = v.videoWidth
      canvas.height = v.videoHeight
      ctx.drawImage(v, 0, 0)
      let found
      try {
        [found] = await reader.readBarcodes(ctx.getImageData(0, 0, canvas.width, canvas.height),
          { formats: ['EAN13', 'EAN8', 'UPCA', 'UPCE'], maxNumberOfSymbols: 1 })
      } catch {
        if (!stopped) problem.value = 'The barcode reader did not load. Type the number instead.'
        return stop()
      }
      if (stopped) return
      if (found?.isValid && /^\d{8,14}$/.test(found.text)) {
        stop()
        emit('code', found.text)
        return
      }
    }
    await new Promise(r => setTimeout(r, 150))
  }
}

function stop() {
  stopped = true
  stream?.getTracks().forEach(t => t.stop())
}
onBeforeUnmount(stop)

function enter() {
  const code = typed.value.replace(/\D/g, '')
  if (code.length < 8 || code.length > 14) return
  stop()
  emit('code', code)
}
</script>

<template>
  <div>
    <v-alert v-if="problem" type="info" variant="tonal" density="compact" class="mb-3">{{ problem }}</v-alert>
    <div v-else class="frame mb-3">
      <video ref="video" playsinline muted />
      <div class="line" />
    </div>
    <form class="d-flex ga-2 align-center" @submit.prevent="enter">
      <v-text-field
        v-model="typed" label="Or type the number" inputmode="numeric" autocomplete="off"
        variant="outlined" density="comfortable" hide-details
      />
      <v-btn type="submit" variant="tonal" height="48">Look up</v-btn>
    </form>
  </div>
</template>

<style scoped>
.frame { position: relative; overflow: hidden; border-radius: 12px; background: #000; aspect-ratio: 4 / 3; }
.frame video { width: 100%; height: 100%; object-fit: cover; }
.line { position: absolute; left: 10%; right: 10%; top: 50%; height: 2px; background: rgb(var(--v-theme-primary)); }
</style>
