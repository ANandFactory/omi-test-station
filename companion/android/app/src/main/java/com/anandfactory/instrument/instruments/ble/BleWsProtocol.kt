package com.anandfactory.instrument.instruments.ble

import org.json.JSONArray
import org.json.JSONObject

/**
 * Strongly-typed BLE WebSocket protocol — matches Go ble_ws_types.go.
 *
 * All messages are [Envelope] with a discriminated [MsgType].
 * Request/response payloads are sealed data classes.
 */

// --- Message type constants (must match Go + Python) ---

enum class MsgType(val wire: String) {
    // Requests (Go → Companion)
    SCAN("scan"),
    CONNECT("connect"),
    DISCONNECT("disconnect"),
    SERVICES("services"),
    READ("read"),
    WRITE("write"),
    NOTIFY_START("notify_start"),
    NOTIFY_STOP("notify_stop"),
    PAIR("pair"),
    // Responses (Companion → Go)
    SCAN_RESULT("scan_result"),
    CONNECTED("connected"),
    DISCONNECTED("disconnected"),
    SERVICES_RESULT("services_result"),
    READ_RESULT("read_result"),
    WRITE_RESULT("write_result"),
    NOTIFY_STARTED("notify_started"),
    NOTIFY_STOPPED("notify_stopped"),
    NOTIFICATION("notification"),
    ERROR("error");

    companion object {
        private val byWire = entries.associateBy { it.wire }
        fun fromWire(wire: String): MsgType? = byWire[wire]
    }
}

// --- Wire envelope ---

data class Envelope(val type: String, val id: String, val data: JSONObject)

fun parseEnvelope(raw: String): Envelope {
    val obj = JSONObject(raw)
    return Envelope(
        type = obj.optString("type", ""),
        id = obj.optString("id", ""),
        data = obj.optJSONObject("data") ?: JSONObject()
    )
}

fun encodeEnvelope(type: MsgType, id: String, data: JSONObject): String =
    JSONObject()
        .put("type", type.wire)
        .put("id", id)
        .put("data", data)
        .toString()

// --- Request payloads ---

sealed class BleRequest {
    abstract val msgType: MsgType

    data class Scan(val timeout: Int) : BleRequest() {
        override val msgType = MsgType.SCAN
    }

    data class Connect(val address: String) : BleRequest() {
        override val msgType = MsgType.CONNECT
    }

    data class Disconnect(val handle: String) : BleRequest() {
        override val msgType = MsgType.DISCONNECT
    }

    data class Services(val handle: String) : BleRequest() {
        override val msgType = MsgType.SERVICES
    }

    data class Read(val handle: String, val uuid: String) : BleRequest() {
        override val msgType = MsgType.READ
    }

    data class Write(val handle: String, val uuid: String, val data: String) : BleRequest() {
        override val msgType = MsgType.WRITE
    }

    data class NotifyStart(val handle: String, val uuid: String, val duration: Int) : BleRequest() {
        override val msgType = MsgType.NOTIFY_START
    }

    data class NotifyStop(val handle: String, val uuid: String) : BleRequest() {
        override val msgType = MsgType.NOTIFY_STOP
    }

    data class Pair(val handle: String) : BleRequest() {
        override val msgType = MsgType.PAIR
    }

    companion object {
        fun parse(type: MsgType, data: JSONObject): BleRequest = when (type) {
            MsgType.SCAN -> Scan(timeout = data.optInt("timeout", 5))
            MsgType.CONNECT -> Connect(address = data.optString("address", ""))
            MsgType.DISCONNECT -> Disconnect(handle = data.optString("handle", ""))
            MsgType.SERVICES -> Services(handle = data.optString("handle", ""))
            MsgType.READ -> Read(handle = data.optString("handle", ""), uuid = data.optString("uuid", ""))
            MsgType.WRITE -> Write(
                handle = data.optString("handle", ""),
                uuid = data.optString("uuid", ""),
                data = data.optString("data", "")
            )
            MsgType.NOTIFY_START -> NotifyStart(
                handle = data.optString("handle", ""),
                uuid = data.optString("uuid", ""),
                duration = data.optInt("duration", 0)
            )
            MsgType.NOTIFY_STOP -> NotifyStop(
                handle = data.optString("handle", ""),
                uuid = data.optString("uuid", "")
            )
            MsgType.PAIR -> Pair(handle = data.optString("handle", ""))
            else -> throw IllegalArgumentException("Not a request type: $type")
        }
    }
}

// --- Response payloads ---

sealed class BleResponse {
    abstract val msgType: MsgType
    abstract fun toJSON(): JSONObject

    data class ScanResult(val devices: List<ScanDevice>) : BleResponse() {
        override val msgType = MsgType.SCAN_RESULT
        override fun toJSON(): JSONObject {
            val arr = JSONArray()
            for (d in devices) arr.put(d.toJSON())
            return JSONObject().put("devices", arr)
        }
    }

    data class Connected(val handle: String, val mtu: Int) : BleResponse() {
        override val msgType = MsgType.CONNECTED
        override fun toJSON() = JSONObject().put("handle", handle).put("mtu", mtu)
    }

    class Disconnected : BleResponse() {
        override val msgType = MsgType.DISCONNECTED
        override fun toJSON() = JSONObject()
    }

    data class ServicesResult(val services: List<ServiceInfo>) : BleResponse() {
        override val msgType = MsgType.SERVICES_RESULT
        override fun toJSON(): JSONObject {
            val arr = JSONArray()
            for (s in services) arr.put(s.toJSON())
            return JSONObject().put("services", arr)
        }
    }

    data class ReadResult(val data: String) : BleResponse() {
        override val msgType = MsgType.READ_RESULT
        override fun toJSON() = JSONObject().put("data", data)
    }

    class WriteResult : BleResponse() {
        override val msgType = MsgType.WRITE_RESULT
        override fun toJSON() = JSONObject()
    }

    class NotifyStarted : BleResponse() {
        override val msgType = MsgType.NOTIFY_STARTED
        override fun toJSON() = JSONObject()
    }

    class NotifyStopped : BleResponse() {
        override val msgType = MsgType.NOTIFY_STOPPED
        override fun toJSON() = JSONObject()
    }

    data class Notification(val handle: String, val uuid: String, val data: String) : BleResponse() {
        override val msgType = MsgType.NOTIFICATION
        override fun toJSON() = JSONObject()
            .put("handle", handle)
            .put("uuid", uuid)
            .put("data", data)
    }

    data class Error(val error: String) : BleResponse() {
        override val msgType = MsgType.ERROR
        override fun toJSON() = JSONObject().put("error", error)
    }
}

// --- Value types ---

data class ScanDevice(val address: String, val name: String, val rssi: Int) {
    fun toJSON() = JSONObject().put("address", address).put("name", name).put("rssi", rssi)
}

data class CharacteristicInfo(val uuid: String, val properties: List<String>) {
    fun toJSON(): JSONObject {
        val propsArr = JSONArray()
        for (p in properties) propsArr.put(p)
        return JSONObject().put("uuid", uuid).put("properties", propsArr)
    }
}

data class ServiceInfo(val uuid: String, val characteristics: List<CharacteristicInfo>) {
    fun toJSON(): JSONObject {
        val chars = JSONArray()
        for (c in characteristics) chars.put(c.toJSON())
        return JSONObject().put("uuid", uuid).put("characteristics", chars)
    }
}
