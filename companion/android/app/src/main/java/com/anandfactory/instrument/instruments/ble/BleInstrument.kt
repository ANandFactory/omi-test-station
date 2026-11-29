package com.anandfactory.instrument.instruments.ble

import android.Manifest
import android.content.Context
import android.util.Log
import com.anandfactory.instrument.core.Instrument
import com.anandfactory.instrument.core.InstrumentStatus
import com.anandfactory.instrument.core.WsHandler
import com.anandfactory.instrument.instruments.audio.AudioPlayer
import com.anandfactory.instrument.server.Route
import com.anandfactory.instrument.server.WebSocketSession
import java.io.InputStream
import java.util.concurrent.LinkedBlockingQueue

class BleInstrument : Instrument {
    override val id = "ble"
    override val displayName = "BLE + Audio"

    @Volatile
    private var _status = InstrumentStatus(InstrumentStatus.State.IDLE)
    override val status: InstrumentStatus get() = _status

    override val requiredPermissions = listOf(
        Manifest.permission.BLUETOOTH_SCAN,
        Manifest.permission.BLUETOOTH_CONNECT,
        Manifest.permission.ACCESS_FINE_LOCATION
    )

    private var bleManager: BleManager? = null
    private var audioPlayer: AudioPlayer? = null

    override fun start(context: Context) {
        if (_status.state == InstrumentStatus.State.ACTIVE) return
        _status = InstrumentStatus(InstrumentStatus.State.STARTING)
        bleManager = BleManager(context)
        audioPlayer = AudioPlayer()
        _status = InstrumentStatus(InstrumentStatus.State.ACTIVE)
        Log.i(TAG, "BLE + Audio instrument started")
    }

    override fun stop() {
        audioPlayer?.stop()
        audioPlayer = null
        bleManager?.closeAll()
        bleManager = null
        _status = InstrumentStatus(InstrumentStatus.State.IDLE)
        Log.i(TAG, "BLE + Audio instrument stopped")
    }

    override fun httpRoutes(): List<Route> = emptyList()

    override fun wsHandler(): WsHandler? {
        return object : WsHandler {
            override fun onConnect(session: WebSocketSession, input: InputStream) {
                val mgr = bleManager ?: throw IllegalStateException("BLE not started")
                handleBleWebSocket(session, input, mgr)
            }
        }
    }

    override fun describe(): Map<String, Any> = mapOf(
        "type" to "ble+audio",
        "protocol" to "websocket",
        "path" to "/ws"
    )

    private fun handleBleWebSocket(session: WebSocketSession, input: InputStream, mgr: BleManager) {
        val activeNotifs = mutableMapOf<String, BleManager.NotificationListener>()
        val activeNotifWriters = mutableMapOf<String, Thread>()

        try {
            while (true) {
                val frame = session.readFrame(input) ?: break

                try {
                    val env = parseEnvelope(String(frame))
                    val msgType = MsgType.fromWire(env.type)

                    if (msgType == null) {
                        session.writeText(encodeEnvelope(MsgType.ERROR, env.id, BleResponse.Error("unknown message type: ${env.type}").toJSON()))
                        continue
                    }

                    val req = BleRequest.parse(msgType, env.data)
                    val resp = handleBleRequest(req, session, mgr, activeNotifs, activeNotifWriters)
                    session.writeText(encodeEnvelope(resp.msgType, env.id, resp.toJSON()))
                } catch (e: Exception) {
                    Log.e(TAG, "WS handler error", e)
                    try {
                        val env = parseEnvelope(String(frame))
                        session.writeText(encodeEnvelope(MsgType.ERROR, env.id, BleResponse.Error(e.message ?: "unknown error").toJSON()))
                    } catch (_: Exception) {}
                }
            }
        } catch (_: Exception) {
        } finally {
            for ((key, listener) in activeNotifs) {
                val handle = key.substringBefore(":")
                mgr.removeNotificationListener(handle, listener)
            }
            activeNotifs.clear()
            for ((_, writer) in activeNotifWriters) {
                writer.interrupt()
            }
            activeNotifWriters.clear()
            Log.i(TAG, "BLE WebSocket closed")
            session.close()
        }
    }

    private fun handleBleRequest(
        req: BleRequest,
        session: WebSocketSession,
        mgr: BleManager,
        activeNotifs: MutableMap<String, BleManager.NotificationListener>,
        activeNotifWriters: MutableMap<String, Thread>
    ): BleResponse = when (req) {

        is BleRequest.Scan -> {
            val devices = mgr.scan(req.timeout)
            BleResponse.ScanResult(devices.map { ScanDevice(it.address, it.name, it.rssi) })
        }

        is BleRequest.Connect -> {
            val result = mgr.connect(req.address)
            BleResponse.Connected(result.handle, result.mtu)
        }

        is BleRequest.Disconnect -> {
            val keysToRemove = activeNotifs.keys.filter { it.startsWith("${req.handle}:") }
            for (key in keysToRemove) {
                val listener = activeNotifs.remove(key)
                if (listener != null) mgr.removeNotificationListener(req.handle, listener)
            }
            mgr.disconnect(req.handle)
            BleResponse.Disconnected()
        }

        is BleRequest.Services -> {
            val services = mgr.discoverServices(req.handle)
            BleResponse.ServicesResult(services.map { svc ->
                ServiceInfo(
                    uuid = svc.uuid,
                    characteristics = svc.characteristics.map { c ->
                        CharacteristicInfo(uuid = c.uuid, properties = c.properties)
                    }
                )
            })
        }

        is BleRequest.Read -> {
            val bytes = mgr.readCharacteristic(req.handle, req.uuid)
            BleResponse.ReadResult(android.util.Base64.encodeToString(bytes, android.util.Base64.NO_WRAP))
        }

        is BleRequest.Write -> {
            val bytes = android.util.Base64.decode(req.data, android.util.Base64.DEFAULT)
            mgr.writeCharacteristic(req.handle, req.uuid, bytes)
            BleResponse.WriteResult()
        }

        is BleRequest.NotifyStart -> {
            val key = "${req.handle}:${req.uuid}"
            var bleRxCount = 0L
            var wsTxCount = 0L
            var wsDropCount = 0L
            val notifStartTime = System.currentTimeMillis()

            val notifQueue = LinkedBlockingQueue<Triple<String, String, ByteArray>>(2048)
            val notifWriter = Thread {
                while (true) {
                    val item = try { notifQueue.take() } catch (_: InterruptedException) { break }
                    try {
                        val notif = BleResponse.Notification(
                            handle = item.first,
                            uuid = item.second,
                            data = android.util.Base64.encodeToString(item.third, android.util.Base64.NO_WRAP)
                        )
                        session.writeText(encodeEnvelope(notif.msgType, "", notif.toJSON()))
                        wsTxCount++
                        if (wsTxCount % 100 == 0L) {
                            val elapsed = (System.currentTimeMillis() - notifStartTime) / 1000.0
                            Log.i(TAG, "NOTIF STATS: ble_rx=$bleRxCount ws_tx=$wsTxCount ws_drop=$wsDropCount q_size=${notifQueue.size} elapsed=${elapsed}s")
                        }
                    } catch (e: Exception) {
                        wsDropCount++
                        Log.d(TAG, "WS notification send failed (#$wsDropCount): ${e.message}")
                    }
                }
            }.apply { isDaemon = true; name = "notif-writer-$key"; start() }

            val listener = BleManager.NotificationListener { _, notifUuid, notifData ->
                bleRxCount++
                if (!notifQueue.offer(Triple(req.handle, notifUuid, notifData))) {
                    wsDropCount++
                }
            }

            activeNotifs[key] = listener
            activeNotifWriters[key] = notifWriter
            mgr.enableNotifications(req.handle, req.uuid)
            mgr.addNotificationListener(req.handle, listener)
            BleResponse.NotifyStarted()
        }

        is BleRequest.NotifyStop -> {
            val key = "${req.handle}:${req.uuid}"
            val listener = activeNotifs.remove(key)
            if (listener != null) mgr.removeNotificationListener(req.handle, listener)
            activeNotifWriters[key]?.interrupt()
            activeNotifWriters.remove(key)
            BleResponse.NotifyStopped()
        }

        is BleRequest.Pair -> {
            BleResponse.WriteResult()
        }

        is BleRequest.AudioPlay -> {
            val player = audioPlayer ?: throw IllegalStateException("Audio not started")
            player.play(req.path, req.loop)
            BleResponse.AudioPlayResult(req.path)
        }

        is BleRequest.AudioStop -> {
            audioPlayer?.stop()
            BleResponse.AudioStopResult()
        }

        is BleRequest.AudioStatus -> {
            BleResponse.AudioStatusResult(audioPlayer?.isPlaying() == true)
        }
    }

    companion object {
        private const val TAG = "ANFBleInstrument"
    }
}
