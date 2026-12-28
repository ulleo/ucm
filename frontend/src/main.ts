import { createApp } from 'vue'
import App from './App.vue'
import ReaderWindow from './ReaderWindow.vue'
import { enableActionLogging } from './bridge'
import './style.css'

enableActionLogging()
const reading = new URLSearchParams(location.search).has('reader')
createApp(reading ? ReaderWindow : App).mount('#app')
