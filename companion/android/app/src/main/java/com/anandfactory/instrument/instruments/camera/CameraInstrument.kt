package com.anandfactory.instrument.instruments.camera

import android.Manifest
import android.content.Context
import android.util.Log
import com.anandfactory.instrument.core.Instrument
import com.anandfactory.instrument.core.InstrumentStatus
import com.anandfactory.instrument.core.WsHandler
import com.anandfactory.instrument.server.BinaryResponse
import com.anandfactory.instrument.server.JsonResponse
import com.anandfactory.instrument.server.Route
import org.json.JSONObject

class CameraInstrument : Instrument {
    override val id = "camera"
    override val displayName = "Camera"
    override val requiredPermissions = listOf(Manifest.permission.CAMERA)

    private var capture: CameraCapture? = null
    @Volatile private var _status = InstrumentStatus(InstrumentStatus.State.IDLE)
    override val status: InstrumentStatus get() = _status

    override fun start(context: Context) {
        if (_status.state == InstrumentStatus.State.ACTIVE) return
        _status = InstrumentStatus(InstrumentStatus.State.STARTING)
        try {
            capture = CameraCapture(context).also { it.start() }
            _status = InstrumentStatus(InstrumentStatus.State.ACTIVE)
            Log.i(TAG, "Camera instrument started")
        } catch (e: Exception) {
            _status = InstrumentStatus(InstrumentStatus.State.ERROR, e.message ?: "unknown")
            Log.e(TAG, "Camera start failed", e)
        }
    }

    override fun stop() {
        capture?.stop()
        capture = null
        _status = InstrumentStatus(InstrumentStatus.State.IDLE)
        Log.i(TAG, "Camera instrument stopped")
    }

    override fun httpRoutes(): List<Route> = listOf(
        Route("GET", "/camera/capture") { query, _ ->
            val cam = capture ?: throw IllegalStateException("Camera not started")
            val crop = query["crop"]?.toIntOrNull() ?: 0
            val torch = query["torch"]?.toBooleanStrictOrNull() ?: false
            val ev = query["ev"]?.toIntOrNull()
            if (ev != null && ev != cam.exposureCompensation) {
                cam.applyExposureCompensation(ev)
                Thread.sleep(500)
            }
            if (torch && !cam.torchEnabled) {
                cam.setTorch(true)
                Thread.sleep(300)
            }
            val internalPath = java.io.File(cam.context.cacheDir, "capture.jpg").absolutePath
            cam.captureToFile(internalPath, crop)
            if (torch && cam.torchEnabled) {
                cam.setTorch(false)
            }
            val jpegBytes = java.io.File(internalPath).readBytes()
            BinaryResponse(200, "image/jpeg", jpegBytes)
        },
        Route("POST", "/camera/torch") { _, body ->
            val cam = capture ?: throw IllegalStateException("Camera not started")
            val json = JSONObject(body)
            val enabled = json.optBoolean("enabled", !cam.torchEnabled)
            cam.setTorch(enabled)
            JsonResponse(200, JSONObject().put("ok", true).put("torch", enabled).toString())
        },
        Route("POST", "/camera/ev") { _, body ->
            val cam = capture ?: throw IllegalStateException("Camera not started")
            val json = JSONObject(body)
            val ev = json.optInt("ev", 0)
            cam.applyExposureCompensation(ev)
            JsonResponse(200, JSONObject().put("ok", true).put("ev", ev).toString())
        }
    )

    override fun wsHandler(): WsHandler? = null

    override fun describe(): Map<String, Any> = mapOf(
        "type" to "camera",
        "routes" to listOf("/camera/capture", "/camera/torch", "/camera/ev")
    )

    companion object {
        private const val TAG = "ANFCameraInstrument"
    }
}
