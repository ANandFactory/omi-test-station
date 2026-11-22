package com.anandfactory.instrument.instruments.audio

import android.content.Context
import android.util.Log
import com.anandfactory.instrument.core.Instrument
import com.anandfactory.instrument.core.InstrumentStatus
import com.anandfactory.instrument.core.WsHandler
import com.anandfactory.instrument.server.JsonResponse
import com.anandfactory.instrument.server.Route
import org.json.JSONObject

class AudioInstrument : Instrument {
    override val id = "audio"
    override val displayName = "Audio Player"
    override val requiredPermissions = emptyList<String>()

    private var player: AudioPlayer? = null
    @Volatile private var _status = InstrumentStatus(InstrumentStatus.State.IDLE)
    override val status: InstrumentStatus get() = _status

    override fun start(context: Context) {
        if (_status.state == InstrumentStatus.State.ACTIVE) return
        _status = InstrumentStatus(InstrumentStatus.State.STARTING)
        player = AudioPlayer()
        _status = InstrumentStatus(InstrumentStatus.State.ACTIVE)
        Log.i(TAG, "Audio instrument started")
    }

    override fun stop() {
        player?.stop()
        player = null
        _status = InstrumentStatus(InstrumentStatus.State.IDLE)
        Log.i(TAG, "Audio instrument stopped")
    }

    override fun httpRoutes(): List<Route> = listOf(
        Route("POST", "/audio/play") { _, body ->
            val p = player ?: throw IllegalStateException("Audio not started")
            val json = JSONObject(body)
            val filePath = json.getString("path")
            val loop = json.optBoolean("loop", false)
            p.play(filePath, loop)
            JsonResponse(200, JSONObject().put("ok", true).put("path", filePath).toString())
        },
        Route("POST", "/audio/stop") { _, _ ->
            player?.stop()
            JsonResponse(200, JSONObject().put("ok", true).toString())
        },
        Route("GET", "/audio/status") { _, _ ->
            JsonResponse(200, JSONObject().put("playing", player?.isPlaying() == true).toString())
        }
    )

    override fun wsHandler(): WsHandler? = null

    override fun describe(): Map<String, Any> = mapOf(
        "type" to "audio",
        "routes" to listOf("/audio/play", "/audio/stop", "/audio/status")
    )

    companion object {
        private const val TAG = "ANFAudioInstrument"
    }
}
