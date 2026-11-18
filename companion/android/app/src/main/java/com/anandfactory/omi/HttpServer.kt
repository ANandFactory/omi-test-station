package com.anandfactory.omi

import android.util.Log
import org.json.JSONObject
import java.io.BufferedReader
import java.io.InputStreamReader
import java.io.OutputStream
import java.net.ServerSocket
import java.net.Socket
import java.security.MessageDigest
import java.util.concurrent.Executors

class HttpServer(
    private val port: Int,
    private val bleManager: BleManager,
    private val cameraCapture: CameraCapture,
    private val audioPlayer: AudioPlayer
) {
    private var serverSocket: ServerSocket? = null
    private val executor = Executors.newCachedThreadPool()
    @Volatile private var running = false

    fun start() {
        running = true
        Thread {
            try {
                serverSocket = ServerSocket(port)
                Log.i(TAG, "Server listening on port $port")
                while (running) {
                    try {
                        val client = serverSocket!!.accept()
                        executor.submit { handleClient(client) }
                    } catch (e: Exception) {
                        if (running) Log.e(TAG, "Accept error", e)
                    }
                }
            } catch (e: Exception) {
                Log.e(TAG, "Server error", e)
            }
        }.start()
    }

    fun stop() {
        running = false
        try { serverSocket?.close() } catch (_: Exception) {}
        executor.shutdownNow()
    }

    private fun handleClient(socket: Socket) {
        try {
            socket.soTimeout = 30000
            val input = BufferedReader(InputStreamReader(socket.getInputStream()))
            val output = socket.getOutputStream()

            val requestLine = input.readLine() ?: return
            val parts = requestLine.split(" ")
            if (parts.size < 2) return

            val method = parts[0]
            val fullPath = parts[1]
            val pathAndQuery = fullPath.split("?", limit = 2)
            val path = pathAndQuery[0]
            val query = if (pathAndQuery.size > 1) parseQuery(pathAndQuery[1]) else emptyMap()

            val headers = mutableMapOf<String, String>()
            var line = input.readLine()
            while (line != null && line.isNotEmpty()) {
                val idx = line.indexOf(":")
                if (idx > 0) {
                    headers[line.substring(0, idx).trim().lowercase()] = line.substring(idx + 1).trim()
                }
                line = input.readLine()
            }

            if (path == "/ws" && headers["upgrade"]?.lowercase() == "websocket") {
                handleBLEWebSocket(socket, output, headers)
                return
            }

            var body = ""
            val contentLength = headers["content-length"]?.toIntOrNull() ?: 0
            if (contentLength > 0) {
                val chars = CharArray(contentLength)
                var read = 0
                while (read < contentLength) {
                    val n = input.read(chars, read, contentLength - read)
                    if (n == -1) break
                    read += n
                }
                body = String(chars, 0, read)
            }

            val response = routeHTTP(method, path, query, body)
            sendHTTPResponse(output, response)
        } catch (e: Exception) {
            Log.e(TAG, "Client handler error", e)
        } finally {
            try { socket.close() } catch (_: Exception) {}
        }
    }

    // --- WebSocket BLE protocol (strongly typed via BleWsProtocol.kt) ---

    private fun handleBLEWebSocket(socket: Socket, output: OutputStream, headers: Map<String, String>) {
        val wsKey = headers["sec-websocket-key"]
        if (wsKey == null) {
            sendHTTPResponse(output, Response(400, """{"error":"missing sec-websocket-key"}"""))
            return
        }

        val handshake = "HTTP/1.1 101 Switching Protocols\r\n" +
            "Upgrade: websocket\r\n" +
            "Connection: Upgrade\r\n" +
            "Sec-WebSocket-Accept: ${wsAcceptKey(wsKey)}\r\n" +
            "\r\n"
        output.write(handshake.toByteArray())
        output.flush()
        socket.soTimeout = 0
        socket.tcpNoDelay = true
        Log.i(TAG, "BLE WebSocket connected")

        val activeNotifs = mutableMapOf<String, BleManager.NotificationListener>()
        val activeNotifWriters = mutableMapOf<String, Thread>()

        try {
            val input = socket.getInputStream()
            while (running && !socket.isClosed) {
                val frame = wsReadFrame(input) ?: break

                try {
                    val env = parseEnvelope(String(frame))
                    val msgType = MsgType.fromWire(env.type)

                    if (msgType == null) {
                        wsSend(output, BleResponse.Error("unknown message type: ${env.type}"), env.id)
                        continue
                    }

                    val req = BleRequest.parse(msgType, env.data)
                    val resp = handleBleRequest(req, output, activeNotifs, activeNotifWriters)
                    wsSend(output, resp, env.id)
                } catch (e: Exception) {
                    Log.e(TAG, "WS handler error", e)
                    try {
                        val env = parseEnvelope(String(frame))
                        wsSend(output, BleResponse.Error(e.message ?: "unknown error"), env.id)
                    } catch (_: Exception) {}
                }
            }
        } catch (_: Exception) {
        } finally {
            for ((key, listener) in activeNotifs) {
                val handle = key.substringBefore(":")
                bleManager.removeNotificationListener(handle, listener)
            }
            activeNotifs.clear()
            for ((_, writer) in activeNotifWriters) {
                writer.interrupt()
            }
            activeNotifWriters.clear()
            Log.i(TAG, "BLE WebSocket closed")
            try { socket.close() } catch (_: Exception) {}
        }
    }

    private fun handleBleRequest(
        req: BleRequest,
        output: OutputStream,
        activeNotifs: MutableMap<String, BleManager.NotificationListener>,
        activeNotifWriters: MutableMap<String, Thread>
    ): BleResponse = when (req) {

        is BleRequest.Scan -> {
            val devices = bleManager.scan(req.timeout)
            BleResponse.ScanResult(devices.map { ScanDevice(it.address, it.name, it.rssi) })
        }

        is BleRequest.Connect -> {
            val result = bleManager.connect(req.address)
            BleResponse.Connected(result.handle, result.mtu)
        }

        is BleRequest.Disconnect -> {
            val keysToRemove = activeNotifs.keys.filter { it.startsWith("${req.handle}:") }
            for (key in keysToRemove) {
                val listener = activeNotifs.remove(key)
                if (listener != null) bleManager.removeNotificationListener(req.handle, listener)
            }
            bleManager.disconnect(req.handle)
            BleResponse.Disconnected()
        }

        is BleRequest.Services -> {
            val services = bleManager.discoverServices(req.handle)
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
            val bytes = bleManager.readCharacteristic(req.handle, req.uuid)
            BleResponse.ReadResult(android.util.Base64.encodeToString(bytes, android.util.Base64.NO_WRAP))
        }

        is BleRequest.Write -> {
            val bytes = android.util.Base64.decode(req.data, android.util.Base64.DEFAULT)
            bleManager.writeCharacteristic(req.handle, req.uuid, bytes)
            BleResponse.WriteResult()
        }

        is BleRequest.NotifyStart -> {
            val key = "${req.handle}:${req.uuid}"
            var bleRxCount = 0L
            var wsTxCount = 0L
            var wsDropCount = 0L
            val notifStartTime = System.currentTimeMillis()

            val notifQueue = java.util.concurrent.LinkedBlockingQueue<Triple<String, String, ByteArray>>(2048)
            val notifWriter = Thread {
                while (true) {
                    val item = try { notifQueue.take() } catch (_: InterruptedException) { break }
                    try {
                        val notif = BleResponse.Notification(
                            handle = item.first,
                            uuid = item.second,
                            data = android.util.Base64.encodeToString(item.third, android.util.Base64.NO_WRAP)
                        )
                        synchronized(output) {
                            wsWriteText(output, encodeEnvelope(notif.msgType, "", notif.toJSON()))
                        }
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
            bleManager.enableNotifications(req.handle, req.uuid)
            bleManager.addNotificationListener(req.handle, listener)
            BleResponse.NotifyStarted()
        }

        is BleRequest.NotifyStop -> {
            val key = "${req.handle}:${req.uuid}"
            val listener = activeNotifs.remove(key)
            if (listener != null) bleManager.removeNotificationListener(req.handle, listener)
            activeNotifWriters[key]?.interrupt()
            activeNotifWriters.remove(key)
            BleResponse.NotifyStopped()
        }

        is BleRequest.Pair -> {
            BleResponse.WriteResult()
        }
    }

    private fun wsSend(output: OutputStream, resp: BleResponse, id: String) {
        synchronized(output) {
            wsWriteText(output, encodeEnvelope(resp.msgType, id, resp.toJSON()))
        }
    }

    // --- HTTP routes (camera, audio, health) ---

    private fun routeHTTP(method: String, path: String, query: Map<String, String>, body: String): HttpResponse {
        return try {
            when {
                path == "/health" -> Response(200, JSONObject()
                    .put("status", "ok")
                    .put("version", BuildConfig.VERSION_NAME)
                    .toString())

                method == "GET" && path == "/camera/capture" -> {
                    val crop = query["crop"]?.toIntOrNull() ?: 0
                    val torch = query["torch"]?.toBooleanStrictOrNull() ?: false
                    val ev = query["ev"]?.toIntOrNull()
                    if (ev != null && ev != cameraCapture.exposureCompensation) {
                        cameraCapture.applyExposureCompensation(ev)
                        Thread.sleep(500)
                    }
                    if (torch && !cameraCapture.torchEnabled) {
                        cameraCapture.setTorch(true)
                        Thread.sleep(300)
                    }
                    val internalPath = java.io.File(cameraCapture.context.cacheDir, "capture.jpg").absolutePath
                    cameraCapture.captureToFile(internalPath, crop)
                    if (torch && cameraCapture.torchEnabled) {
                        cameraCapture.setTorch(false)
                    }
                    val jpegBytes = java.io.File(internalPath).readBytes()
                    BinaryResponse(200, "image/jpeg", jpegBytes)
                }

                method == "POST" && path == "/camera/torch" -> {
                    val json = JSONObject(body)
                    val enabled = json.optBoolean("enabled", !cameraCapture.torchEnabled)
                    cameraCapture.setTorch(enabled)
                    Response(200, JSONObject().put("ok", true).put("torch", enabled).toString())
                }

                method == "POST" && path == "/camera/ev" -> {
                    val json = JSONObject(body)
                    val ev = json.optInt("ev", 0)
                    cameraCapture.applyExposureCompensation(ev)
                    Response(200, JSONObject().put("ok", true).put("ev", ev).toString())
                }

                method == "POST" && path == "/audio/play" -> {
                    val json = JSONObject(body)
                    val filePath = json.getString("path")
                    val loop = json.optBoolean("loop", false)
                    audioPlayer.play(filePath, loop)
                    Response(200, JSONObject().put("ok", true).put("path", filePath).toString())
                }

                method == "POST" && path == "/audio/stop" -> {
                    audioPlayer.stop()
                    Response(200, JSONObject().put("ok", true).toString())
                }

                method == "GET" && path == "/audio/status" -> {
                    Response(200, JSONObject().put("playing", audioPlayer.isPlaying()).toString())
                }

                else -> Response(404, """{"error":"not found","path":"$path"}""")
            }
        } catch (e: Exception) {
            Log.e(TAG, "Route error: $path", e)
            Response(500, JSONObject().put("error", e.message ?: "unknown error").toString())
        }
    }

    // --- Wire helpers ---

    private fun wsReadFrame(input: java.io.InputStream): ByteArray? {
        val b1 = input.read()
        if (b1 == -1) return null
        val opcode = b1 and 0x0F
        if (opcode == 0x08) return null

        val b2 = input.read()
        if (b2 == -1) return null
        val masked = (b2 and 0x80) != 0
        var len = (b2 and 0x7F).toLong()
        if (len == 126L) {
            len = ((input.read() shl 8) or input.read()).toLong()
        } else if (len == 127L) {
            len = 0
            for (i in 0 until 8) len = (len shl 8) or input.read().toLong()
        }
        val mask = if (masked) ByteArray(4).also { input.read(it) } else null
        val payload = ByteArray(len.toInt())
        var read = 0
        while (read < payload.size) {
            val n = input.read(payload, read, payload.size - read)
            if (n == -1) break
            read += n
        }
        if (mask != null) {
            for (i in payload.indices) payload[i] = (payload[i].toInt() xor mask[i % 4].toInt()).toByte()
        }
        if (opcode == 0x09) {
            return wsReadFrame(input)
        }
        return payload
    }

    private fun wsWriteText(output: OutputStream, text: String) {
        val payload = text.toByteArray()
        output.write(0x81.toInt())
        when {
            payload.size < 126 -> output.write(payload.size)
            payload.size < 65536 -> {
                output.write(126)
                output.write(payload.size shr 8)
                output.write(payload.size and 0xFF)
            }
            else -> {
                output.write(127)
                val len = payload.size.toLong()
                for (i in 7 downTo 0) output.write((len shr (8 * i)).toInt() and 0xFF)
            }
        }
        output.write(payload)
        output.flush()
    }

    private fun wsAcceptKey(key: String): String {
        val magic = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"
        val sha1 = MessageDigest.getInstance("SHA-1").digest((key + magic).toByteArray())
        return android.util.Base64.encodeToString(sha1, android.util.Base64.NO_WRAP)
    }

    private fun sendHTTPResponse(output: OutputStream, response: HttpResponse) {
        val statusText = when (response.status) {
            200 -> "OK"
            400 -> "Bad Request"
            404 -> "Not Found"
            500 -> "Internal Server Error"
            else -> "Unknown"
        }
        val bodyBytes = response.bodyBytes()
        val header = "HTTP/1.1 ${response.status} $statusText\r\n" +
            "Content-Type: ${response.contentType}\r\n" +
            "Content-Length: ${bodyBytes.size}\r\n" +
            "Connection: close\r\n" +
            "\r\n"
        output.write(header.toByteArray())
        output.write(bodyBytes)
        output.flush()
    }

    private fun parseQuery(query: String): Map<String, String> {
        val map = mutableMapOf<String, String>()
        for (pair in query.split("&")) {
            val kv = pair.split("=", limit = 2)
            if (kv.size == 2) map[kv[0]] = java.net.URLDecoder.decode(kv[1], "UTF-8")
        }
        return map
    }

    open class HttpResponse(val status: Int, val contentType: String) {
        open fun bodyBytes(): ByteArray = ByteArray(0)
    }

    class Response(status: Int, val body: String) : HttpResponse(status, "application/json") {
        override fun bodyBytes(): ByteArray = body.toByteArray()
    }

    class BinaryResponse(status: Int, contentType: String, val data: ByteArray) : HttpResponse(status, contentType) {
        override fun bodyBytes(): ByteArray = data
    }

    companion object {
        private const val TAG = "OmiHttpServer"
    }
}
