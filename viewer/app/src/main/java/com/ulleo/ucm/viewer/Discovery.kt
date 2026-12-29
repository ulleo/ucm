package com.ulleo.ucm.viewer

import android.Manifest
import android.content.Context
import android.content.pm.PackageManager
import android.net.nsd.NsdManager
import android.net.nsd.NsdServiceInfo
import android.os.Build
import android.os.Handler
import android.os.Looper
import kotlinx.coroutines.channels.awaitClose
import kotlinx.coroutines.flow.callbackFlow
import java.net.Inet4Address

internal fun Context.canReachLan() = Build.VERSION.SDK_INT < 37 ||
    checkSelfPermission(Manifest.permission.ACCESS_LOCAL_NETWORK) == PackageManager.PERMISSION_GRANTED

internal data class Nearby(val name: String, val address: Endpoint)

// Android 8 的 NSD 同时只能解析一项服务。所有状态由主线程更新，关闭发现后忽略迟到的解析。
@Suppress("DEPRECATION")
internal fun discover(context: Context) = callbackFlow<List<Nearby>> {
    val manager = context.getSystemService(NsdManager::class.java)
    val main = Handler(Looper.getMainLooper())
    val pending = mutableMapOf<String, NsdServiceInfo>()
    val found = mutableMapOf<String, List<Nearby>>()
    var resolving = false
    var stopped = false
    fun publish() { trySend(found.values.flatten().distinctBy { it.address }) }

    fun next() {
        if (resolving || stopped) return
        val service = pending.values.firstOrNull() ?: return
        val name = service.serviceName
        resolving = true
        val callback = object : NsdManager.ResolveListener {
            private fun finish(info: NsdServiceInfo?) {
                main.post {
                    if (stopped) return@post
                    resolving = false
                    if (pending[name] === service) {
                        pending.remove(name)
                        if (info != null && info.port in 1..65535) {
                            val hosts = if (Build.VERSION.SDK_INT >= 34) info.hostAddresses else listOfNotNull(info.host)
                            found[name] = hosts.filterIsInstance<Inet4Address>().map {
                                Nearby(name, Endpoint(it.hostAddress!!, info.port))
                            }
                            publish()
                        }
                    }
                    next()
                }
            }

            override fun onResolveFailed(info: NsdServiceInfo, code: Int) = finish(null)
            override fun onServiceResolved(info: NsdServiceInfo) = finish(info)
        }
        try {
            manager.resolveService(service, callback)
        } catch (_: RuntimeException) {
            callback.onResolveFailed(service, 0)
        }
    }

    val listener = object : NsdManager.DiscoveryListener {
        override fun onStartDiscoveryFailed(type: String, error: Int) { close() }
        override fun onStopDiscoveryFailed(type: String, error: Int) { close() }
        override fun onDiscoveryStarted(type: String) = Unit
        override fun onDiscoveryStopped(type: String) { close() }
        override fun onServiceFound(info: NsdServiceInfo) {
            main.post {
                pending[info.serviceName] = info
                next()
            }
        }

        override fun onServiceLost(info: NsdServiceInfo) {
            main.post {
                pending.remove(info.serviceName)
                found.remove(info.serviceName)
                publish()
            }
        }
    }

    try {
        manager.discoverServices("_ucm._tcp.", NsdManager.PROTOCOL_DNS_SD, listener)
    } catch (_: RuntimeException) {
        close()
    }
    awaitClose {
        main.post {
            stopped = true
            runCatching { manager.stopServiceDiscovery(listener) }
        }
    }
}
