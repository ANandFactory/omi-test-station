package com.omi.companion

import android.util.Log
import org.json.JSONArray
import org.json.JSONObject
import java.io.BufferedReader
import java.io.InputStreamReader
import java.io.OutputStream
import java.net.ServerSocket
import java.net.Socket
import java.util.concurrent.Executors

class HttpServer(
    private val port: Int,
    private val bleManager: BleManager,
    private val cameraCapture: CameraCapture
) {
    private var serverSocket: ServerSocket? = null
    private val executor = Executors.newFixedThreadPool(4)
    @Volatile private var running = false

    fun start() {
        running = true
        Thread {
            try {
                serverSocket = ServerSocket(port)
                Log.i(TAG, "HTTP server listening on port $port")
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

            val response = route(method, path, query, body)
            sendResponse(output, response)
        } catch (e: Exception) {
            Log.e(TAG, "Client handler error", e)
        } finally {
            try { socket.close() } catch (_: Exception) {}
        }
    }

    private fun route(method: String, path: String, query: Map<String, String>, body: String): HttpResponse {
        return try {
            when {
                path == "/health" -> Response(200, JSONObject().put("status", "ok").put("version", "1.0.0").toString())

                method == "GET" && path == "/ble/scan" -> {
                    val timeout = query["timeout"]?.toIntOrNull() ?: 5
                    val devices = bleManager.scan(timeout)
                    val arr = JSONArray()
                    for (d in devices) {
                        arr.put(JSONObject().put("address", d.address).put("name", d.name).put("rssi", d.rssi))
                    }
                    Response(200, arr.toString())
                }

                method == "POST" && path == "/ble/connect" -> {
                    val json = JSONObject(body)
                    val address = json.getString("address")
                    val result = bleManager.connect(address)
                    Response(200, JSONObject().put("handle", result.handle).put("mtu", result.mtu).toString())
                }

                method == "POST" && path == "/ble/disconnect" -> {
                    val json = JSONObject(body)
                    val handle = json.getString("handle")
                    bleManager.disconnect(handle)
                    Response(200, JSONObject().put("ok", true).toString())
                }

                method == "GET" && path == "/ble/services" -> {
                    val handle = query["handle"] ?: return Response(400, """{"error":"missing handle"}""")
                    val services = bleManager.discoverServices(handle)
                    val arr = JSONArray()
                    for (svc in services) {
                        val chars = JSONArray()
                        for (c in svc.characteristics) {
                            val propsArr = JSONArray()
                            for (p in c.properties) propsArr.put(p)
                            chars.put(JSONObject()
                                .put("uuid", c.uuid)
                                .put("properties", propsArr))
                        }
                        arr.put(JSONObject().put("uuid", svc.uuid).put("characteristics", chars))
                    }
                    Response(200, arr.toString())
                }

                method == "POST" && path == "/ble/read" -> {
                    val json = JSONObject(body)
                    val handle = json.getString("handle")
                    val uuid = json.getString("uuid")
                    val data = bleManager.readCharacteristic(handle, uuid)
                    Response(200, JSONObject().put("data", android.util.Base64.encodeToString(data, android.util.Base64.NO_WRAP)).toString())
                }

                method == "POST" && path == "/ble/write" -> {
                    val json = JSONObject(body)
                    val handle = json.getString("handle")
                    val uuid = json.getString("uuid")
                    val data = android.util.Base64.decode(json.getString("data"), android.util.Base64.DEFAULT)
                    bleManager.writeCharacteristic(handle, uuid, data)
                    Response(200, JSONObject().put("ok", true).toString())
                }

                method == "POST" && path == "/ble/notify" -> {
                    val json = JSONObject(body)
                    val handle = json.getString("handle")
                    val uuid = json.getString("uuid")
                    bleManager.enableNotifications(handle, uuid)
                    Response(200, JSONObject().put("ok", true).toString())
                }

                method == "GET" && path == "/ble/notifications" -> {
                    val handle = query["handle"] ?: return Response(400, """{"error":"missing handle"}""")
                    val timeoutMs = query["timeout_ms"]?.toLongOrNull() ?: 5000
                    val items = bleManager.drainNotifications(handle, timeoutMs)
                    val arr = JSONArray()
                    for (item in items) {
                        arr.put(JSONObject()
                            .put("uuid", item.uuid)
                            .put("data", android.util.Base64.encodeToString(item.data, android.util.Base64.NO_WRAP)))
                    }
                    Response(200, arr.toString())
                }

                method == "GET" && path == "/camera/capture" -> {
                    val internalPath = java.io.File(cameraCapture.context.cacheDir, "capture.jpg").absolutePath
                    cameraCapture.captureToFile(internalPath)
                    val jpegBytes = java.io.File(internalPath).readBytes()
                    BinaryResponse(200, "image/jpeg", jpegBytes)
                }

                else -> Response(404, """{"error":"not found","path":"$path"}""")
            }
        } catch (e: Exception) {
            Log.e(TAG, "Route error: $path", e)
            Response(500, JSONObject().put("error", e.message ?: "unknown error").toString())
        }
    }

    private fun sendResponse(output: OutputStream, response: HttpResponse) {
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
