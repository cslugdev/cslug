<script setup lang="ts">
// An island: rendered by the server as a fallback (see home.templ), mounted here in the browser.
import { useT } from '@cslug/client'
import { ref } from 'vue'

const props = defineProps<{ start: number }>()
const { t } = useT()
const count = ref(props.start)
</script>

<template>
  <button type="button" class="counter" @click="count++">{{ t('home.clicks', { count }) }}</button>
</template>
