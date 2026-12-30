package com.ulleo.ucm.viewer

import android.app.Application
import android.os.Build
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.lifecycle.AndroidViewModel
import androidx.lifecycle.viewModelScope
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.Deferred
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import java.io.File
import javax.net.ssl.SSLException

internal enum class Mode(val label: String) { Auto("自动"), Phone("手机"), TV("电视") }
internal enum class Panel { Computers, Confirm, Password, Settings, Books }

internal class ViewerModel(application: Application) : AndroidViewModel(application) {
    val device = Device(application)
    private val prefs = application.getSharedPreferences("viewer", 0)
    private var job: Job? = null
    private var savingAddress = false
    private var updateCheck: Job? = null
    var checkedLogin by mutableStateOf(false)
        private set
    private var connection: Connection? = null
    private var computer: Computer? = null

    var mode by mutableStateOf(Mode.valueOf(prefs.getString("mode", null) ?: "Auto"))
        private set
    var panel by mutableStateOf(Panel.Computers)
        private set
    var message by mutableStateOf("")
    var busy by mutableStateOf(false)
        private set
    var login by mutableStateOf<Login?>(null)
        private set
    var remote by mutableStateOf<ViewerRemote?>(null)
        private set
    var update by mutableStateOf<Update?>(null)
        private set
    var installer by mutableStateOf<File?>(null)
        private set

    init {
        viewModelScope.launch(Dispatchers.IO) { device.removeInstalledUpdates() }
    }

    val code get() = computer?.code.orEmpty()
    val computerAddress get() = computer?.address.toString()
    val forwardedPrimary get() = computer?.takeIf { it.address != it.primaryAddress }?.primaryAddress

    fun select(mode: Mode) {
        this.mode = mode
        prefs.edit().putString("mode", mode.name).apply()
    }

    fun start() {
        if (checkedLogin) return
        operate {
            val saved = try {
                withContext(Dispatchers.IO) {
                    runCatching { device.restore() }.getOrElse {
                        device.forget()
                        throw ViewerFailure("invalid", "本机登录信息已失效，请重新登录")
                    }
                }
            } finally {
                checkedLogin = true
            } ?: return@operate
            login = saved
            val link = saved.computer().connect()
            val ready = CompletableDeferred<Unit>()
            attach(link, saved, ready)
            val cached = remote
            try {
                resume(saved, link)
                if (cached === remote) ready.complete(Unit)
            } catch (e: Exception) {
                if (e !is ViewerFailure || e.code != "offline") {
                    stopAccess()
                    throw e
                }
                ready.completeExceptionally(e)
                message = e.message
            } finally {
                ready.cancel()
            }
        }
    }

    private fun operate(action: suspend () -> Unit) {
        if (busy) return
        message = ""
        busy = true
        job = viewModelScope.launch {
            try {
                action()
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                when {
                    e is ViewerFailure && e.code == "unauthorized" -> forget("登录已失效，请重新登录")
                    e is ViewerFailure && e.code == "identity" -> {
                        stopAccess()
                        message = e.message
                    }
                    e is ViewerFailure && e.code == "updateViewer" ->
                        message = "连接协议已更新，请在电脑上导出新版 Viewer 并手动安装"
                    e is ViewerFailure && e.code == "updateUCM" -> message = "请先在电脑上更新 UCM"
                    e is ViewerFailure -> message = e.message
                    e is SSLException -> message = if (login == null)
                        "无法确认电脑身份，请核对地址、网络和系统时间。使用转发地址时，请选「通过内网穿透配对」。"
                    else "无法确认电脑身份，请核对地址、网络和系统时间"
                    else -> message = "操作未完成，请检查电脑地址、远程阅读服务和本机可用空间"
                }
            } finally {
                busy = false
            }
        }
    }

    private fun stopAccess() {
        updateCheck?.cancel()
        connection?.cancel()
        remote = null
        connection = null
        computer = null
        update = null
        installer = null
        panel = Panel.Computers
    }

    fun choose(address: Endpoint) = operate {
        val peer = probe(address)
        val saved = login
        if (saved != null && saved.root.contentEquals(peer.root.encoded)) {
            resume(saved.primary(peer.address), peer.connect())
        } else {
            if (saved != null) {
                stopAccess()
                message = "这台电脑的身份与上次不同。请重新核对后再登录。"
            }
            computer = peer
            panel = Panel.Confirm
        }
    }

    fun pairForwarded(external: Endpoint, primary: Endpoint) = operate {
        check(login == null && panel == Panel.Computers)
        computer = probeForwarded(external, primary)
        panel = Panel.Confirm
    }

    fun confirm() = operate {
        val link = checkNotNull(computer).connect()
        link.hello()
        connection = link
        panel = Panel.Password
    }

    fun authenticate(password: String) = operate {
        val link = checkNotNull(connection)
        val token = link.login(password, Build.MODEL)
        val session = link.session(token)
        val next = link.computer.newLogin(token, session)
        withContext(Dispatchers.IO) {
            if (login != null) device.forget()
            device.save(next)
        }
        attach(link, next)
    }

    fun retry() = operate { resume(checkNotNull(login)) }

    fun choosePrimary() = operate { resume(checkNotNull(login).primary()) }

    fun chooseBackup(address: Endpoint) = operate {
        // 切换只恢复既有登录，失败后不重新配对或改试其他地址。
        resume(checkNotNull(login).backup(address))
    }

    fun removeBackup() = operate {
        val saved = checkNotNull(login)
        if (saved.useBackup || saved.backupAddress == null) return@operate
        val next = saved.copy(backupAddress = null)
        saveAddress(next)
        login = next
    }

    private suspend fun resume(saved: Login, link: Connection = saved.computer().connect()) {
        val next = saved.copy(session = link.session(saved.token))
        saveAddress(next)
        attach(link, next)
    }

    // 会话通过后，避免用户返回时只更新了磁盘记录。撤权仍可通过 invalidate 终止访问。
    private suspend fun saveAddress(next: Login) {
        savingAddress = true
        try {
            withContext(Dispatchers.IO) { device.save(next) }
        } finally {
            savingAddress = false
        }
    }

    private fun attach(link: Connection, saved: Login, ready: Deferred<Unit>? = null) {
        val reuse = connection === link && remote?.library == saved.session.library
        if (connection !== link) connection?.cancel()
        connection = link
        computer = link.computer
        login = saved
        updateCheck?.cancel()
        clearInstaller()
        update = null
        val session = saved.session
        val library = session.library
        if (session.compatibility != "ok" || session.reading != 1 || library.epoch.isEmpty() || library.workspaceId.isEmpty()) {
            remote = null
            panel = Panel.Settings
        } else if (!reuse) {
            remote = link.remote(saved.token, library, device.cache(saved), ready, onReconnect = { current ->
                viewModelScope.launch {
                    if (link === connection && !busy) offerUpdate(link, saved.token, current)
                }
            }) { reason ->
                viewModelScope.launch { if (link === connection) invalidate(reason) }
            }
            panel = Panel.Books
        }
        if (ready == null) offerUpdate(link, saved.token, session)
    }

    private fun offerUpdate(link: Connection, token: String, session: Session) {
        if (!session.updateAvailable || session.compatibility == "updateUCM") return
        updateCheck = viewModelScope.launch {
            try {
                update = link.newerUpdate(token)
            } catch (e: ViewerFailure) {
                // An optional check must not interrupt browsing. Loss of access still takes priority.
                if (link === connection && e.code in setOf("unauthorized", "identity")) invalidate(e.code)
            }
        }
    }

    private fun invalidate(reason: String) {
        job?.cancel()
        busy = false
        stopAccess()
        when (reason) {
            "unauthorized" -> operate { forget("登录已失效，请重新登录") }
            "identity" -> message = "电脑身份已变化，请重新核对校验码"
            else -> retry()
        }
    }

    fun settings() {
        panel = Panel.Settings
        message = ""
    }

    fun changeAddress() {
        message = ""
        panel = Panel.Computers
    }

    fun back() {
        message = ""
        if (busy) {
            if (!savingAddress) job?.cancel()
            return
        }
        panel = when {
            panel == Panel.Confirm || panel == Panel.Password -> Panel.Computers
            panel == Panel.Computers && connection != null && login != null -> Panel.Settings
            remote != null -> Panel.Books
            else -> Panel.Computers
        }
    }

    private suspend fun forget(note: String) {
        stopAccess()
        login = null
        withContext(Dispatchers.IO) { device.forget() }
        message = note
    }

    fun logout() = operate {
        val link = login?.computer()?.connect()
        val token = login?.token
        forget("已退出登录，本机阅读记录已保留")
        if (link != null && token != null) {
            try {
                link.logout(token)
            } catch (e: ViewerFailure) {
                if (e.code != "unauthorized") message = "本机已退出。未能通知电脑，可在 UCM 上移除此设备。"
            }
        }
    }

    fun checkUpdate() = operate {
        updateCheck?.cancel()
        clearInstaller()
        update = null
        update = checkNotNull(connection).newerUpdate(checkNotNull(login).token)
        if (update == null) message = "已是最新版本"
    }

    fun download() = operate {
        val info = checkNotNull(update)
        val link = checkNotNull(connection)
        val token = checkNotNull(login).token
        installer = withContext(Dispatchers.IO) { device.download(link, token, info) }
    }

    fun clearInstaller() {
        installer?.delete()
        installer = null
    }

    override fun onCleared() {
        connection?.cancel()
    }
}
