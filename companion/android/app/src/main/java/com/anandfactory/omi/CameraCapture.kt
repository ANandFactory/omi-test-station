package com.anandfactory.omi

import android.annotation.SuppressLint
import android.content.Context
import android.graphics.BitmapFactory
import android.graphics.BitmapRegionDecoder
import android.graphics.ImageFormat
import android.graphics.Rect
import android.graphics.SurfaceTexture
import android.hardware.camera2.*
import android.hardware.camera2.params.MeteringRectangle
import android.media.ImageReader
import android.os.Handler
import android.os.HandlerThread
import android.util.Log
import android.view.Surface
import java.io.ByteArrayOutputStream
import java.io.File
import java.io.FileOutputStream
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit

@SuppressLint("MissingPermission")
class CameraCapture(val context: Context) {
    private var handlerThread: HandlerThread? = null
    private var handler: Handler? = null
    private var cameraDevice: CameraDevice? = null
    private var captureSession: CameraCaptureSession? = null
    private var imageReader: ImageReader? = null
    private var previewSurface: Surface? = null
    private var surfaceTexture: SurfaceTexture? = null
    private var jpegWidth = 0
    private var jpegHeight = 0
    private var sensorArraySize: Rect? = null
    var torchEnabled: Boolean = false
    var exposureCompensation: Int = 0
    private var aeCompensationRange: android.util.Range<Int>? = null
    private var aeCompensationStep: Float = 1f/6f

    fun start() {
        handlerThread = HandlerThread("CameraThread").also { it.start() }
        handler = Handler(handlerThread!!.looper)
        openCameraAndStartPreview()
    }

    fun stop() {
        try { captureSession?.close() } catch (_: Exception) {}
        try { cameraDevice?.close() } catch (_: Exception) {}
        try { imageReader?.close() } catch (_: Exception) {}
        try { previewSurface?.release() } catch (_: Exception) {}
        try { surfaceTexture?.release() } catch (_: Exception) {}
        captureSession = null
        cameraDevice = null
        imageReader = null
        previewSurface = null
        surfaceTexture = null
        handlerThread?.quitSafely()
        handlerThread = null
        handler = null
    }

    private fun centerMeteringRegion(): Array<MeteringRectangle> {
        val sensor = sensorArraySize ?: return emptyArray()
        val cx = sensor.width() / 2
        val cy = sensor.height() / 2
        val size = minOf(sensor.width(), sensor.height()) / 5
        val rect = Rect(cx - size, cy - size, cx + size, cy + size)
        return arrayOf(MeteringRectangle(rect, MeteringRectangle.METERING_WEIGHT_MAX))
    }

    private fun openCameraAndStartPreview() {
        val cameraManager = context.getSystemService(Context.CAMERA_SERVICE) as CameraManager
        val cameraId = cameraManager.cameraIdList.firstOrNull()
            ?: throw RuntimeException("No camera available")

        val characteristics = cameraManager.getCameraCharacteristics(cameraId)
        sensorArraySize = characteristics.get(CameraCharacteristics.SENSOR_INFO_ACTIVE_ARRAY_SIZE)
        aeCompensationRange = characteristics.get(CameraCharacteristics.CONTROL_AE_COMPENSATION_RANGE)
        val stepRational = characteristics.get(CameraCharacteristics.CONTROL_AE_COMPENSATION_STEP)
        if (stepRational != null) aeCompensationStep = stepRational.toFloat()
        Log.i(TAG, "AE compensation range: $aeCompensationRange step: $aeCompensationStep")
        val map = characteristics.get(CameraCharacteristics.SCALER_STREAM_CONFIGURATION_MAP)
            ?: throw RuntimeException("No stream configuration")

        val sizes = map.getOutputSizes(ImageFormat.JPEG)
        val size = sizes.firstOrNull() ?: throw RuntimeException("No JPEG sizes available")
        jpegWidth = size.width
        jpegHeight = size.height

        imageReader = ImageReader.newInstance(jpegWidth, jpegHeight, ImageFormat.JPEG, 2)

        surfaceTexture = SurfaceTexture(0).also {
            it.setDefaultBufferSize(640, 480)
        }
        previewSurface = Surface(surfaceTexture)

        val openLatch = CountDownLatch(1)
        cameraManager.openCamera(cameraId, object : CameraDevice.StateCallback() {
            override fun onOpened(camera: CameraDevice) {
                cameraDevice = camera
                openLatch.countDown()
            }
            override fun onDisconnected(camera: CameraDevice) {
                camera.close()
                cameraDevice = null
            }
            override fun onError(camera: CameraDevice, error: Int) {
                Log.e(TAG, "Camera error: $error")
                camera.close()
                cameraDevice = null
                openLatch.countDown()
            }
        }, handler)

        if (!openLatch.await(5, TimeUnit.SECONDS)) {
            throw RuntimeException("Camera open timeout")
        }
        val camera = cameraDevice ?: throw RuntimeException("Camera failed to open")

        val sessionLatch = CountDownLatch(1)
        camera.createCaptureSession(
            listOf(previewSurface, imageReader!!.surface),
            object : CameraCaptureSession.StateCallback() {
                override fun onConfigured(session: CameraCaptureSession) {
                    captureSession = session
                    sessionLatch.countDown()
                }
                override fun onConfigureFailed(session: CameraCaptureSession) {
                    Log.e(TAG, "Session configure failed")
                    sessionLatch.countDown()
                }
            },
            handler
        )

        if (!sessionLatch.await(5, TimeUnit.SECONDS)) {
            throw RuntimeException("Camera session timeout")
        }

        val regions = centerMeteringRegion()
        val previewRequest = camera.createCaptureRequest(CameraDevice.TEMPLATE_PREVIEW).apply {
            addTarget(previewSurface!!)
            applyCommonSettings(this, regions)
        }
        captureSession?.setRepeatingRequest(previewRequest.build(), null, handler)
        Log.i(TAG, "Preview started — AF/AE metering center, torch=${torchEnabled}, ev=$exposureCompensation")
    }

    fun applyExposureCompensation(ev: Int) {
        exposureCompensation = ev
        val camera = cameraDevice ?: return
        val session = captureSession ?: return
        val surface = previewSurface ?: return
        val regions = centerMeteringRegion()
        val request = camera.createCaptureRequest(CameraDevice.TEMPLATE_PREVIEW).apply {
            addTarget(surface)
            applyCommonSettings(this, regions)
        }
        session.setRepeatingRequest(request.build(), null, handler)
        Log.i(TAG, "EV compensation set to $ev (${ev * aeCompensationStep} EV)")
    }

    private fun applyCommonSettings(builder: CaptureRequest.Builder, regions: Array<MeteringRectangle>) {
        builder.apply {
            set(CaptureRequest.CONTROL_MODE, CaptureRequest.CONTROL_MODE_AUTO)
            set(CaptureRequest.CONTROL_AF_MODE, CaptureRequest.CONTROL_AF_MODE_CONTINUOUS_PICTURE)
            set(CaptureRequest.CONTROL_AE_MODE, CaptureRequest.CONTROL_AE_MODE_ON)
            set(CaptureRequest.CONTROL_AWB_MODE, CaptureRequest.CONTROL_AWB_MODE_AUTO)
            if (torchEnabled) {
                set(CaptureRequest.FLASH_MODE, CaptureRequest.FLASH_MODE_TORCH)
            }
            if (exposureCompensation != 0) {
                val range = aeCompensationRange
                val clamped = if (range != null) exposureCompensation.coerceIn(range.lower, range.upper) else exposureCompensation
                set(CaptureRequest.CONTROL_AE_EXPOSURE_COMPENSATION, clamped)
            }
            if (regions.isNotEmpty()) {
                set(CaptureRequest.CONTROL_AF_REGIONS, regions)
                set(CaptureRequest.CONTROL_AE_REGIONS, regions)
            }
        }
    }

    fun setTorch(enabled: Boolean) {
        torchEnabled = enabled
        val camera = cameraDevice ?: return
        val session = captureSession ?: return
        val surface = previewSurface ?: return
        val regions = centerMeteringRegion()
        val request = camera.createCaptureRequest(CameraDevice.TEMPLATE_PREVIEW).apply {
            addTarget(surface)
            applyCommonSettings(this, regions)
        }
        session.setRepeatingRequest(request.build(), null, handler)
        Log.i(TAG, "Torch ${if (enabled) "ON" else "OFF"}")
    }

    fun captureToFile(outputPath: String, cropPercent: Int = 0) {
        if (cameraDevice == null) {
            Log.w(TAG, "Camera disconnected — reopening")
            openCameraAndStartPreview()
            Thread.sleep(500)
        }
        val camera = cameraDevice ?: throw RuntimeException("Camera not open")
        val session = captureSession ?: throw RuntimeException("No capture session")
        val reader = imageReader ?: throw RuntimeException("No image reader")

        val captureLatch = CountDownLatch(1)
        var capturedBytes: ByteArray? = null

        reader.setOnImageAvailableListener({ r ->
            val image = r.acquireLatestImage()
            if (image != null) {
                val buffer = image.planes[0].buffer
                capturedBytes = ByteArray(buffer.remaining())
                buffer.get(capturedBytes!!)
                image.close()
                captureLatch.countDown()
            }
        }, handler)

        val regions = centerMeteringRegion()
        val captureRequest = camera.createCaptureRequest(CameraDevice.TEMPLATE_STILL_CAPTURE).apply {
            addTarget(reader.surface)
            applyCommonSettings(this, regions)
        }

        session.capture(captureRequest.build(), object : CameraCaptureSession.CaptureCallback() {
            override fun onCaptureCompleted(session: CameraCaptureSession, request: CaptureRequest, result: TotalCaptureResult) {
                Log.i(TAG, "Capture completed")
            }
        }, handler)

        if (!captureLatch.await(10, TimeUnit.SECONDS)) {
            throw RuntimeException("Capture timeout")
        }

        var bytes = capturedBytes ?: throw RuntimeException("No image data captured")

        if (cropPercent in 1..99) {
            bytes = centerCrop(bytes, cropPercent)
        }

        val file = File(outputPath)
        file.parentFile?.mkdirs()
        FileOutputStream(file).use { it.write(bytes) }
        Log.i(TAG, "Saved ${bytes.size} bytes to $outputPath" +
            if (cropPercent > 0) " (center ${cropPercent}% crop)" else " (${jpegWidth}x${jpegHeight})")
    }

    private fun centerCrop(jpegBytes: ByteArray, percent: Int): ByteArray {
        val decoder = BitmapRegionDecoder.newInstance(jpegBytes, 0, jpegBytes.size, false)
            ?: throw RuntimeException("Failed to create region decoder")
        val w = decoder.width
        val h = decoder.height
        val cropW = w * percent / 100
        val cropH = h * percent / 100
        val left = (w - cropW) / 2
        val top = (h - cropH) / 2
        val rect = Rect(left, top, left + cropW, top + cropH)

        val bitmap = decoder.decodeRegion(rect, BitmapFactory.Options())
        decoder.recycle()

        val out = ByteArrayOutputStream()
        bitmap.compress(android.graphics.Bitmap.CompressFormat.JPEG, 90, out)
        bitmap.recycle()
        return out.toByteArray()
    }

    companion object {
        private const val TAG = "OmiCamera"
    }
}
