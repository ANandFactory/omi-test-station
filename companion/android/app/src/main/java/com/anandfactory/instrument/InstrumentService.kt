package com.anandfactory.instrument

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.Service
import android.content.Intent
import android.os.Build
import android.os.IBinder
import android.util.Log

import com.anandfactory.instrument.core.InstrumentRegistry
import com.anandfactory.instrument.instruments.audio.AudioInstrument
import com.anandfactory.instrument.instruments.ble.BleInstrument
import com.anandfactory.instrument.instruments.camera.CameraInstrument
import com.anandfactory.instrument.server.HttpServer

class InstrumentService : Service() {
    private var httpServer: HttpServer? = null
    private var registry: InstrumentRegistry? = null

    override fun onCreate() {
        super.onCreate()
        createNotificationChannel()

        val reg = InstrumentRegistry(this)
        reg.register(BleInstrument())
        reg.register(CameraInstrument())
        reg.register(AudioInstrument())
        reg.activateAll()
        registry = reg

        httpServer = HttpServer(PORT, reg, BuildConfig.VERSION_NAME).also { it.start() }

        startForeground(NOTIFICATION_ID, buildNotification())
        Log.i(TAG, "Instrument service started on port $PORT")
    }

    override fun onDestroy() {
        httpServer?.stop()
        registry?.deactivateAll()
        Log.i(TAG, "Instrument service stopped")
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
                "ANF Instrument",
                NotificationManager.IMPORTANCE_LOW
            ).apply {
                description = "AnandFactory test station instrument service"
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
            .setContentTitle("ANF Instrument")
            .setContentText("Instruments on port $PORT")
            .setSmallIcon(android.R.drawable.stat_sys_data_bluetooth)
            .setContentIntent(pendingIntent)
            .setOngoing(true)
            .build()
    }

    companion object {
        private const val TAG = "ANFInstrumentService"
        const val PORT = 8585
        private const val NOTIFICATION_ID = 1
        private const val CHANNEL_ID = "anf_instrument"
    }
}
