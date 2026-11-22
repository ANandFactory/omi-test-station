package com.anandfactory.instrument.core

import android.content.Context
import android.util.Log
import com.anandfactory.instrument.server.Route

class InstrumentRegistry(private val context: Context) {
    private val instruments = LinkedHashMap<String, Instrument>()

    fun register(instrument: Instrument) {
        instruments[instrument.id] = instrument
        Log.i(TAG, "Registered instrument: ${instrument.id} (${instrument.displayName})")
    }

    fun get(id: String): Instrument? = instruments[id]

    fun all(): List<Instrument> = instruments.values.toList()

    fun activate(id: String) {
        val inst = instruments[id] ?: throw IllegalArgumentException("Unknown instrument: $id")
        if (inst.status.state != InstrumentStatus.State.ACTIVE) {
            Log.i(TAG, "Activating instrument: $id")
            inst.start(context)
        }
    }

    fun deactivate(id: String) {
        val inst = instruments[id] ?: return
        if (inst.status.state != InstrumentStatus.State.IDLE) {
            Log.i(TAG, "Deactivating instrument: $id")
            inst.stop()
        }
    }

    fun activateAll() {
        instruments.values.forEach { it.start(context) }
    }

    fun deactivateAll() {
        instruments.values.reversed().forEach { it.stop() }
    }

    fun collectRoutes(): List<Route> {
        return instruments.values.flatMap { it.httpRoutes() }
    }

    fun activeWsHandler(): WsHandler? {
        return instruments.values
            .filter { it.status.state == InstrumentStatus.State.ACTIVE }
            .mapNotNull { it.wsHandler() }
            .firstOrNull()
    }

    fun autoActivateForRoute(path: String): Boolean {
        for (inst in instruments.values) {
            if (inst.status.state == InstrumentStatus.State.ACTIVE) continue
            for (route in inst.httpRoutes()) {
                if (route.path == path) {
                    Log.i(TAG, "Auto-activating ${inst.id} for route $path")
                    inst.start(context)
                    return true
                }
            }
        }
        return false
    }

    fun autoActivateWs(): WsHandler? {
        for (inst in instruments.values) {
            val handler = inst.wsHandler()
            if (handler != null && inst.status.state != InstrumentStatus.State.ACTIVE) {
                Log.i(TAG, "Auto-activating ${inst.id} for WebSocket")
                inst.start(context)
            }
            if (handler != null && inst.status.state == InstrumentStatus.State.ACTIVE) {
                return handler
            }
        }
        return null
    }

    fun healthSummary(): Map<String, String> {
        return instruments.values.associate { it.id to it.status.state.name.lowercase() }
    }

    fun discovery(): List<Map<String, Any>> {
        return instruments.values.map { inst ->
            mapOf(
                "id" to inst.id,
                "name" to inst.displayName,
                "status" to inst.status.state.name.lowercase(),
                "detail" to inst.status.detail,
                "capabilities" to inst.describe()
            )
        }
    }

    companion object {
        private const val TAG = "InstrumentRegistry"
    }
}
