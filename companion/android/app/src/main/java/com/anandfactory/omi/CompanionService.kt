package com.anandfactory.omi

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.Service
import android.content.Intent
import android.os.Build
import android.os.IBinder
import android.util.Log

class CompanionService : Service() {
    private var httpServer: HttpServer? = null
    private var bleManager: BleManager? = null
    private var cameraCapture: CameraCapture? = null
    private var audioPlayer: AudioPlayer? = null

    override fun onCreate() {
        super.onCreate()
        createNotificationChannel()

        bleManager = BleManager(this)
        cameraCapture = CameraCapture(this).also { it.start() }
        audioPlayer = AudioPlayer()
        httpServer = HttpServer(PORT, bleManager!!, cameraCapture!!, audioPlayer!!).also { it.start() }

        val notification = buildNotification()
        startForeground(NOTIFICATION_ID, notification)
        Log.i(TAG, "Companion service started on port $PORT")
    }

    override fun onDestroy() {
        httpServer?.stop()
        audioPlayer?.stop()
        cameraCapture?.stop()
        bleManager?.closeAll()
        Log.i(TAG, "Companion service stopped")
        super.onDestroy()
    }

    override fun onBind(intent: Intent?): IBinder? = null

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        return START_STICKY
    }

    private fun createNotificationChannel() {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            val channel = NotificationChannel(
                CHANNEL_ID,
                "Omi Companion",
                NotificationManager.IMPORTANCE_LOW
            ).apply {
                description = "Omi test station companion service"
            }
            val manager = getSystemService(NotificationManager::class.java)
            manager.createNotificationChannel(channel)
        }
    }

    private fun buildNotification(): Notification {
        val intent = Intent(this, MainActivity::class.java)
        val pendingIntent = PendingIntent.getActivity(
            this, 0, intent, PendingIntent.FLAG_IMMUTABLE
        )

        return Notification.Builder(this, CHANNEL_ID)
            .setContentTitle("Omi Companion")
            .setContentText("BLE WebSocket + HTTP on port $PORT")
            .setSmallIcon(android.R.drawable.stat_sys_data_bluetooth)
            .setContentIntent(pendingIntent)
            .setOngoing(true)
            .build()
    }

    companion object {
        private const val TAG = "OmiCompanionService"
        const val PORT = 8585
        private const val NOTIFICATION_ID = 1
        private const val CHANNEL_ID = "omi_companion"
    }
}
