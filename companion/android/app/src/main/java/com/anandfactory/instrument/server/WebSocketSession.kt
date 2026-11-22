package com.anandfactory.instrument.server

import java.io.InputStream
import java.io.OutputStream
import java.net.Socket
import java.security.MessageDigest

class WebSocketSession(
    private val socket: Socket,
    private val output: OutputStream
) {
    fun readFrame(input: InputStream): ByteArray? {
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
            return readFrame(input)
        }
        return payload
    }

    fun writeText(text: String) {
        synchronized(output) {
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
    }

    fun close() {
        try { socket.close() } catch (_: Exception) {}
    }

    companion object {
        fun acceptKey(wsKey: String): String {
            val magic = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"
            val sha1 = MessageDigest.getInstance("SHA-1").digest((wsKey + magic).toByteArray())
            return android.util.Base64.encodeToString(sha1, android.util.Base64.NO_WRAP)
        }

        fun writeHandshake(output: OutputStream, wsKey: String) {
            val handshake = "HTTP/1.1 101 Switching Protocols\r\n" +
                "Upgrade: websocket\r\n" +
                "Connection: Upgrade\r\n" +
                "Sec-WebSocket-Accept: ${acceptKey(wsKey)}\r\n" +
                "\r\n"
            output.write(handshake.toByteArray())
            output.flush()
        }
    }
}
