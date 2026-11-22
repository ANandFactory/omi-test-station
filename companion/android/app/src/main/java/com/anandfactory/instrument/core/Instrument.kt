package com.anandfactory.instrument.core

import android.content.Context
import com.anandfactory.instrument.server.Route
import com.anandfactory.instrument.server.WebSocketSession

interface WsHandler {
    fun onConnect(session: WebSocketSession, input: java.io.InputStream)
}

interface Instrument {
    val id: String
    val displayName: String
    val status: InstrumentStatus
    val requiredPermissions: List<String>

    fun start(context: Context)
    fun stop()
    fun httpRoutes(): List<Route>
    fun wsHandler(): WsHandler?
    fun describe(): Map<String, Any>
}
