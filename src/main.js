import { createApp } from 'vue'
import { initWailsBridge } from './bridge/wailsBridge.js'
import App from './App.vue'
import '@xterm/xterm/css/xterm.css'
import './style.css'
import './workflow/workflow.css'

initWailsBridge()
createApp(App).mount('#app')
