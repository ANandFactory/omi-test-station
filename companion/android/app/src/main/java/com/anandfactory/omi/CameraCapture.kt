package com.anandfactory.omi

import android.annotation.SuppressLint
import android.content.Context
import android.graphics.ImageFormat
import android.graphics.SurfaceTexture
import android.hardware.camera2.*
import android.media.ImageReader
import android.os.Handler
import android.os.HandlerThread
import android.util.Log
import android.view.Surface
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

    private fun openCameraAndStartPreview() {
        val cameraManager = context.getSystemService(Context.CAMERA_SERVICE) as CameraManager
        val cameraId = cameraManager.cameraIdList.firstOrNull()
            ?: throw RuntimeException("No camera available")

        val characteristics = cameraManager.getCameraCharacteristics(cameraId)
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

        val previewRequest = camera.createCaptureRequest(CameraDevice.TEMPLATE_PREVIEW).apply {
            addTarget(previewSurface!!)
            set(CaptureRequest.CONTROL_MODE, CaptureRequest.CONTROL_MODE_AUTO)
            set(CaptureRequest.CONTROL_AF_MODE, CaptureRequest.CONTROL_AF_MODE_CONTINUOUS_PICTURE)
            set(CaptureRequest.CONTROL_AE_MODE, CaptureRequest.CONTROL_AE_MODE_ON)
            set(CaptureRequest.CONTROL_AWB_MODE, CaptureRequest.CONTROL_AWB_MODE_AUTO)
        }
        captureSession?.setRepeatingRequest(previewRequest.build(), null, handler)
        Log.i(TAG, "Preview started — AE/AWB converging")
    }

    fun captureToFile(outputPath: String) {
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

        val captureRequest = camera.createCaptureRequest(CameraDevice.TEMPLATE_STILL_CAPTURE).apply {
            addTarget(reader.surface)
            set(CaptureRequest.CONTROL_MODE, CaptureRequest.CONTROL_MODE_AUTO)
            set(CaptureRequest.CONTROL_AF_MODE, CaptureRequest.CONTROL_AF_MODE_CONTINUOUS_PICTURE)
            set(CaptureRequest.CONTROL_AE_MODE, CaptureRequest.CONTROL_AE_MODE_ON)
            set(CaptureRequest.CONTROL_AWB_MODE, CaptureRequest.CONTROL_AWB_MODE_AUTO)
        }

        session.capture(captureRequest.build(), object : CameraCaptureSession.CaptureCallback() {
            override fun onCaptureCompleted(session: CameraCaptureSession, request: CaptureRequest, result: TotalCaptureResult) {
                Log.i(TAG, "Capture completed")
            }
        }, handler)

        if (!captureLatch.await(10, TimeUnit.SECONDS)) {
            throw RuntimeException("Capture timeout")
        }

        val bytes = capturedBytes ?: throw RuntimeException("No image data captured")
        val file = File(outputPath)
        file.parentFile?.mkdirs()
        FileOutputStream(file).use { it.write(bytes) }
        Log.i(TAG, "Saved ${bytes.size} bytes to $outputPath (${jpegWidth}x${jpegHeight})")
    }

    companion object {
        private const val TAG = "OmiCamera"
    }
}
