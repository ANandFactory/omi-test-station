package com.anandfactory.instrument.server

data class Route(
    val method: String,
    val path: String,
    val handler: (query: Map<String, String>, body: String) -> HttpResponse
)

open class HttpResponse(val status: Int, val contentType: String) {
    open fun bodyBytes(): ByteArray = ByteArray(0)
}

class JsonResponse(status: Int, val body: String) : HttpResponse(status, "application/json") {
    override fun bodyBytes(): ByteArray = body.toByteArray()
}

class BinaryResponse(status: Int, contentType: String, val data: ByteArray) : HttpResponse(status, contentType) {
    override fun bodyBytes(): ByteArray = data
}
