import { createApp } from 'vue'
import App from './App.vue'
import ReaderWindow from './ReaderWindow.vue'
import { enableActionLogging } from './bridge'
import './style.css'

// A hidden login window needs the Wails runtime for single-instance
// activation, but mounting App would restore the library before disks mount.
const params = new URLSearchParams(location.search)
if (!params.has('background')) {
  enableActionLogging()
  createApp(params.has('reader') ? ReaderWindow : App).mount('#app')
}
