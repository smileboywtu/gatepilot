import { createApp } from 'vue'
import './style.css'
import App from './App.vue'
import { initTheme } from '@/lib/themes'

initTheme()

createApp(App).mount('#app')
