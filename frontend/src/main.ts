import { createApp } from 'vue'
import App from './App.vue'
import ReaderWindow from './ReaderWindow.vue'
import { enableActionLogging } from './bridge'
import './style.css'

enableActionLogging()
createApp(new URLSearchParams(location.search).has('reader') ? ReaderWindow : App).mount('#app')
