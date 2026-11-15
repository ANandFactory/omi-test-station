package com.omi.companion

import android.annotation.SuppressLint
import android.content.Context
import android.graphics.ImageFormat
import android.hardware.camera2.*
import android.media.ImageReader
import android.os.Handler
import android.os.HandlerThread
import android.util.Log
import java.io.File
import java.io.FileOutputStream
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit

@SuppressLint("MissingPermission")
class CameraCapture(val context: Context) {
    private var handlerThread: HandlerThread? = null
    private var handler: Handler? = null

    fun start() {
        handlerThread = HandlerThread("CameraThread").also { it.start() }
        handler = Handler(handlerThread!!.looper)
    }

    fun stop() {
        handlerThread?.quitSafely()
        handlerThread = null
        handler = null
    }

    fun captureToFile(outputPath: String) {
        val cameraManager = context.getSystemService(Context.CAMERA_SERVICE) as CameraManager
        val cameraId = cameraManager.cameraIdList.firstOrNull()
            ?: throw RuntimeException("No camera available")

        val characteristics = cameraManager.getCameraCharacteristics(cameraId)
        val map = characteristics.get(CameraCharacteristics.SCALER_STREAM_CONFIGURATION_MAP)
            ?: throw RuntimeException("No stream configuration")

        val sizes = map.getOutputSizes(ImageFormat.JPEG)
        val size = sizes.firstOrNull() ?: throw RuntimeException("No JPEG sizes available")

        val imageReader = ImageReader.newInstance(size.width, size.height, ImageFormat.JPEG, 1)
        val captureLatch = CountDownLatch(1)
        var capturedBytes: ByteArray? = null

        imageReader.setOnImageAvailableListener({ reader ->
            val image = reader.acquireLatestImage()
            if (image != null) {
                val buffer = image.planes[0].buffer
                capturedBytes = ByteArray(buffer.remaining())
                buffer.get(capturedBytes!!)
                image.close()
                captureLatch.countDown()
            }
        }, handler)

        val openLatch = CountDownLatch(1)
        var cameraDevice: CameraDevice? = null

        cameraManager.openCamera(cameraId, object : CameraDevice.StateCallback() {
            override fun onOpened(camera: CameraDevice) {
                cameraDevice = camera
                openLatch.countDown()
            }
            override fun onDisconnected(camera: CameraDevice) { camera.close() }
            override fun onError(camera: CameraDevice, error: Int) {
                Log.e(TAG, "Camera error: $error")
                camera.close()
                openLatch.countDown()
            }
        }, handler)

        if (!openLatch.await(5, TimeUnit.SECONDS)) {
            throw RuntimeException("Camera open timeout")
        }
        val camera = cameraDevice ?: throw RuntimeException("Camera failed to open")

        try {
            val sessionLatch = CountDownLatch(1)
            var captureSession: CameraCaptureSession? = null

            camera.createCaptureSession(
                listOf(imageReader.surface),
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
            val session = captureSession ?: throw RuntimeException("Camera session failed")

            val captureRequest = camera.createCaptureRequest(CameraDevice.TEMPLATE_STILL_CAPTURE).apply {
                addTarget(imageReader.surface)
                set(CaptureRequest.CONTROL_MODE, CaptureRequest.CONTROL_MODE_AUTO)
                set(CaptureRequest.CONTROL_AF_MODE, CaptureRequest.CONTROL_AF_MODE_CONTINUOUS_PICTURE)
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
            Log.i(TAG, "Saved ${bytes.size} bytes to $outputPath")

            session.close()
        } finally {
            camera.close()
            imageReader.close()
        }
    }

    companion object {
        private const val TAG = "OmiCamera"
    }
}
