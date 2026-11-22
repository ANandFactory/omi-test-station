package com.anandfactory.instrument.server

import android.util.Log
import com.anandfactory.instrument.core.InstrumentRegistry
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
    private val registry: InstrumentRegistry,
    private val versionName: String = "2.0.0"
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
                handleWebSocketUpgrade(socket, output, headers)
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

    private fun handleWebSocketUpgrade(socket: Socket, output: OutputStream, headers: Map<String, String>) {
        val wsKey = headers["sec-websocket-key"]
        if (wsKey == null) {
            sendHTTPResponse(output, JsonResponse(400, """{"error":"missing sec-websocket-key"}"""))
            return
        }

        val handler = registry.activeWsHandler() ?: registry.autoActivateWs()
        if (handler == null) {
            sendHTTPResponse(output, JsonResponse(503, """{"error":"no WebSocket instrument active"}"""))
            return
        }

        WebSocketSession.writeHandshake(output, wsKey)
        socket.soTimeout = 0
        socket.tcpNoDelay = true
        Log.i(TAG, "WebSocket connected")

        val session = WebSocketSession(socket, output)
        try {
            handler.onConnect(session, socket.getInputStream())
        } finally {
            Log.i(TAG, "WebSocket closed")
            session.close()
        }
    }

    private fun routeHTTP(method: String, path: String, query: Map<String, String>, body: String): HttpResponse {
        return try {
            when {
                path == "/health" -> healthResponse()
                path == "/instruments" -> instrumentsResponse()
                method == "POST" && path.matches(Regex("/instruments/[a-z]+/activate")) -> {
                    val id = path.split("/")[2]
                    activateInstrument(id)
                }
                method == "POST" && path.matches(Regex("/instruments/[a-z]+/deactivate")) -> {
                    val id = path.split("/")[2]
                    deactivateInstrument(id)
                }
                else -> {
                    for (route in registry.collectRoutes()) {
                        if (route.method == method && route.path == path) {
                            return route.handler(query, body)
                        }
                    }
                    registry.autoActivateForRoute(path)
                    for (route in registry.collectRoutes()) {
                        if (route.method == method && route.path == path) {
                            return route.handler(query, body)
                        }
                    }
                    JsonResponse(404, """{"error":"not found","path":"$path"}""")
                }
            }
        } catch (e: Exception) {
            Log.e(TAG, "Route error: $path", e)
            JsonResponse(500, JSONObject().put("error", e.message ?: "unknown error").toString())
        }
    }

    private fun healthResponse(): HttpResponse {
        val obj = JSONObject()
            .put("status", "ok")
            .put("version", versionName)
        for ((id, state) in registry.healthSummary()) {
            obj.put(id, state)
        }
        return JsonResponse(200, obj.toString())
    }

    private fun instrumentsResponse(): HttpResponse {
        val arr = JSONArray()
        for (item in registry.discovery()) {
            val obj = JSONObject()
            for ((k, v) in item) {
                obj.put(k, v)
            }
            arr.put(obj)
        }
        return JsonResponse(200, JSONObject().put("instruments", arr).toString())
    }

    private fun activateInstrument(id: String): HttpResponse {
        return try {
            registry.activate(id)
            val inst = registry.get(id)!!
            JsonResponse(200, JSONObject()
                .put("ok", true)
                .put("id", id)
                .put("status", inst.status.state.name.lowercase())
                .toString())
        } catch (e: Exception) {
            JsonResponse(400, JSONObject().put("error", e.message ?: "unknown").toString())
        }
    }

    private fun deactivateInstrument(id: String): HttpResponse {
        return try {
            registry.deactivate(id)
            JsonResponse(200, JSONObject()
                .put("ok", true)
                .put("id", id)
                .put("status", "idle")
                .toString())
        } catch (e: Exception) {
            JsonResponse(400, JSONObject().put("error", e.message ?: "unknown").toString())
        }
    }

    private fun sendHTTPResponse(output: OutputStream, response: HttpResponse) {
        val statusText = when (response.status) {
            200 -> "OK"
            201 -> "Created"
            400 -> "Bad Request"
            404 -> "Not Found"
            500 -> "Internal Server Error"
            503 -> "Service Unavailable"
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

    companion object {
        private const val TAG = "ANFHttpServer"
    }
}
