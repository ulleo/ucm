package com.ulleo.ucm.viewer

import android.app.Application
import android.os.Build
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.core.content.edit
import androidx.lifecycle.AndroidViewModel
import androidx.lifecycle.viewModelScope
import com.ulleo.ucm.viewer.sync.EhSync
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineStart
import kotlinx.coroutines.Deferred
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import java.io.File
import javax.net.ssl.SSLException

internal enum class Mode(val label: String) { Auto("自动"), Phone("手机"), TV("电视") }
internal enum class Panel { Computers, Confirm, Password, Settings, Books }
internal val prefetchOptions = listOf(0, 1, 3, 5, 8)

internal enum class CacheSize(private val mib: Int) {
    Default(0), MiB128(128), MiB256(256), MiB512(512), GiB1(1024), GiB2(2048);

    private fun limit(tv: Boolean) = if (this != Default) mib else if (tv) 128 else 256
    fun bytes(tv: Boolean) = limit(tv).toLong() shl 20
    fun label(tv: Boolean) = when {
        this == Default -> "默认 · ${limit(tv)} MiB"
        mib >= 1024 -> "${mib / 1024} GiB"
        else -> "$mib MiB"
    }
}

internal class ViewerModel(application: Application) : AndroidViewModel(application) {
    val device = Device(application)
    private val prefs = application.getSharedPreferences("viewer", 0)
    private var job: Job? = null
    private var savingAddress = false
    private var updateCheck: Job? = null
    var checkedLogin by mutableStateOf(false)
        private set
    private var connection: Connection? = null
    private var pairing: Connection? = null

    var mode by mutableStateOf(Mode.valueOf(prefs.getString("mode", null) ?: "Auto"))
        private set
    var nightMode by mutableStateOf(prefs.getBoolean("nightMode", false))
        private set
    var cacheSize by mutableStateOf(prefs.getString("cacheSize", null)?.let { name ->
        CacheSize.entries.find { it.name == name }
    } ?: CacheSize.Default)
        private set
    var prefetchAhead by mutableIntStateOf(prefs.getInt("prefetchAhead", 3).takeIf { it in prefetchOptions } ?: 3)
        private set
    var panel by mutableStateOf(Panel.Computers)
        private set
    var message by mutableStateOf("")
    var busy by mutableStateOf(false)
        private set
    var savedComputer by mutableStateOf<SavedComputer?>(null)
        private set
    var addressForm by mutableStateOf(AddressFormState())
        private set
    val login get() = savedComputer as? Login
    var remote by mutableStateOf<ViewerRemote?>(null)
        private set
    var update by mutableStateOf<Update?>(null)
        private set
    var installer by mutableStateOf<File?>(null)
        private set

    init {
        viewModelScope.launch(Dispatchers.IO) { device.removeInstalledUpdates() }
    }

    val code get() = pairing?.computer?.code.orEmpty()
    val computerAddress get() = pairing?.computer?.address.toString()
    val forwardedPrimary get() = pairing?.computer?.takeIf { it.address != it.primaryAddress }?.primaryAddress

    fun select(mode: Mode) {
        this.mode = mode
        prefs.edit().putString("mode", mode.name).apply()
    }

    fun toggleNightMode() {
        nightMode = !nightMode
        prefs.edit { putBoolean("nightMode", nightMode) }
    }

    fun selectCacheSize(size: CacheSize) {
        cacheSize = size
        prefs.edit { putString("cacheSize", size.name) }
    }

    fun selectPrefetch(ahead: Int) {
        require(ahead in prefetchOptions)
        prefetchAhead = ahead
        prefs.edit { putInt("prefetchAhead", ahead) }
    }

    fun start() {
        if (checkedLogin) return
        operate {
            val saved = try {
                withContext(Dispatchers.IO) {
                    runCatching { device.restore() }.getOrElse {
                        device.deleteLogin()
                        device.clearLoginData()
                        throw ViewerFailure("invalid", "本机登录信息已失效，请重新登录")
                    }
                }
            } finally {
                checkedLogin = true
            } ?: return@operate
            savedComputer = saved
            if (saved !is Login) return@operate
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
        // 返回会清空 pairing，授权失败归属要按请求发起时的状态判断。
        val wasPairing = pairing != null
        message = ""
        busy = true
        job = viewModelScope.launch(start = CoroutineStart.LAZY) {
            try {
                action()
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                when {
                    e is ViewerFailure && e.code == "unauthorized" && !wasPairing && login != null -> expireLogin()
                    e is ViewerFailure && e.code == "identity" -> {
                        stopAccess()
                        message = e.message
                    }
                    e is ViewerFailure && e.code == "updateViewer" ->
                        message = "连接协议已更新，请在电脑上导出新版 Viewer 并手动安装"
                    e is ViewerFailure && e.code == "updateUCM" -> message = "请先在电脑上更新 UCM"
                    e is ViewerFailure -> message = e.message
                    e is SSLException -> message = if (savedComputer == null)
                        "无法确认电脑身份，请核对地址、网络和系统时间。使用转发地址时，请选「通过内网穿透配对」。"
                    else "无法确认电脑身份，请核对地址、网络和系统时间。使用外网入口时，请选「通过内网穿透重新配对」。"
                    else -> message = "操作未完成，请检查电脑地址、远程阅读服务和本机可用空间"
                }
            } finally {
                if (job === coroutineContext[Job]) busy = false
            }
        }
        job?.start()
    }

    private fun stopAccess() {
        updateCheck?.cancel()
        connection?.cancel()
        remote = null
        connection = null
        pairing = null
        update = null
        installer = null
        panel = Panel.Computers
    }

    fun choose(address: Endpoint) = operate { chooseComputer(probe(address)) }

    private suspend fun chooseComputer(peer: Computer) {
        val saved = savedComputer
        when {
            saved == null || !saved.matches(peer) -> beginPairing(peer)
            saved is Login -> resume(saved.primary(peer.address), peer.connect(), selected = true)
            else -> requestPassword(peer.connect())
        }
    }

    fun pairPrimary() = operate {
        beginPairing(probe(checkNotNull(savedComputer).primaryAddress))
    }

    fun pairForwarded(external: Endpoint, primary: Endpoint) = operate {
        beginPairing(probeForwarded(external, primary))
    }

    private fun beginPairing(peer: Computer) {
        check(panel == Panel.Computers)
        stopAccess()
        if (savedComputer?.matches(peer) == false) message = "这台电脑的身份与上次不同。请重新核对后再登录。"
        pairing = peer.connect()
        panel = Panel.Confirm
    }

    fun confirm() = operate {
        check(panel == Panel.Confirm)
        requestPassword(checkNotNull(pairing))
    }

    private suspend fun requestPassword(link: Connection) {
        link.hello()
        pairing = link
        panel = Panel.Password
    }

    fun authenticate(password: String) = operate {
        check(panel == Panel.Password)
        val link = checkNotNull(pairing)
        link.finishPairing(password, Build.MODEL, savedComputer, onReplaced = ::endSyncGrant) { next ->
            saveAddress(next)
            attach(link, next)
        }
    }

    fun retry() = operate { resume(checkNotNull(login)) }

    fun choosePrimary() = operate {
        when (val saved = checkNotNull(savedComputer)) {
            is Login -> resume(saved.primary(), selected = true)
            is RememberedComputer -> chooseComputer(probe(saved.primaryAddress))
        }
    }

    fun chooseBackup(address: Endpoint) = operate {
        when (val saved = checkNotNull(savedComputer)) {
            is Login -> resume(saved.backup(address), selected = true)
            is RememberedComputer -> chooseComputer(saved.probeBackup(address))
        }
    }

    fun removeBackup() = operate {
        val saved = checkNotNull(login)
        if (saved.useBackup || saved.backupAddress == null) return@operate
        val next = saved.copy(backupAddress = null)
        saveAddress(next)
        savedComputer = next
    }

    private suspend fun resume(saved: Login, link: Connection = saved.computer().connect(), selected: Boolean = false) {
        val session = try {
            link.session(saved.token)
        } catch (e: ViewerFailure) {
            if (!selected || e.code != "unauthorized") throw e
            // 手选的地址刚通过证书核验，可在同一线路改用新密码。成功前仍记住上次的选择。
            expireLogin()
            return requestPassword(link)
        }
        val next = saved.copy(session = session)
        saveAddress(next)
        attach(link, next)
    }

    // 会话通过后，避免用户返回时只更新了磁盘记录。撤权仍可通过 invalidate 终止访问。
    private suspend fun saveAddress(next: Login) {
        val previous = login
        savingAddress = true
        try {
            withContext(Dispatchers.IO) { device.save(next, previous) }
        } finally {
            savingAddress = false
        }
    }

    private fun attach(link: Connection, saved: Login, ready: Deferred<Unit>? = null) {
        val reuse = connection === link && remote?.library == saved.session.library
        if (connection !== link) connection?.cancel()
        connection = link
        pairing = null
        savedComputer = saved
        addressForm = AddressFormState()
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
        val interrupted = job
        interrupted?.cancel()
        busy = false
        stopAccess()
        when (reason) {
            "unauthorized" -> operate { expireLogin(interrupted) }
            "identity" -> message = identityHint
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
        if (savingAddress) return
        if (busy) job?.cancel()
        if (pairing != null) return stopAccess()
        if (busy) return
        panel = when {
            panel == Panel.Computers && connection != null && login != null -> Panel.Settings
            remote != null -> Panel.Books
            else -> Panel.Computers
        }
    }

    private suspend fun endSyncGrant(previous: Login) {
        EhSync.endStoredGrant(getApplication(), previous)
    }

    private suspend fun expireLogin(interrupted: Job? = null) {
        val previous = login ?: return
        val remembered = previous.expired()
        stopAccess()
        savedComputer = remembered
        savingAddress = true
        try {
            val stored = withContext(NonCancellable + Dispatchers.IO) {
                endSyncGrant(previous)
                // 阅读或检查更新发现撤权时，先等正在写入的旧登录结束，避免其覆盖撤权结果。
                interrupted?.join()
                runCatching { device.expire(remembered) }.isSuccess
            }
            if (!stored) message = "未能保存电脑地址，请检查本机可用空间"
        } finally {
            savingAddress = false
        }
    }

    private suspend fun clearConnection() = withContext(NonCancellable) {
        val loaded = savedComputer
        stopAccess()
        val previous = withContext(Dispatchers.IO) {
            forgetStoredLogin(loaded, device::restore, device::deleteLogin)
        }
        checkedLogin = true
        savedComputer = null
        addressForm = AddressFormState()
        try {
            withContext(Dispatchers.IO) { device.clearLoginData() }
        } finally {
            // 即便缓存或密钥清理失败，本机已不能恢复刚删除的登录。
            if (previous != null) endSyncGrant(previous)
        }
    }

    fun deleteConnection() = operate {
        clearConnection()
        message = "已删除本机连接配置，可以重新配对"
    }

    fun logout() = operate {
        val link = login?.computer()?.connect()
        val token = login?.token
        clearConnection()
        message = if (token == null) "已忘记电脑，本机阅读记录已保留" else "已退出登录，本机阅读记录已保留"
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
