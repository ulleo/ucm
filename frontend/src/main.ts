import { createApp } from 'vue'
import Desktop from './Desktop.vue'
import ReaderWindow from './ReaderWindow.vue'
import { enableActionLogging } from './bridge'
import './style.css'

enableActionLogging()
createApp(new URLSearchParams(location.search).has('reader') ? ReaderWindow : Desktop).mount('#app')
