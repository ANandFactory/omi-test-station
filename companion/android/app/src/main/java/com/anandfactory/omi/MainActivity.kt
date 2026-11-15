package com.anandfactory.omi

import android.Manifest
import android.app.Activity
import android.content.Intent
import android.content.pm.PackageManager
import android.os.Build
import android.os.Bundle
import android.widget.Button
import android.widget.TextView

class MainActivity : Activity() {
    private var serviceRunning = false
    private lateinit var statusText: TextView
    private lateinit var toggleButton: Button

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        setContentView(R.layout.activity_main)

        statusText = findViewById(R.id.statusText)
        toggleButton = findViewById(R.id.toggleButton)

        toggleButton.setOnClickListener {
            if (serviceRunning) {
                stopCompanionService()
            } else {
                requestPermissionsAndStart()
            }
        }

        requestPermissionsAndStart()
    }

    private fun requestPermissionsAndStart() {
        val perms = mutableListOf(
            Manifest.permission.ACCESS_FINE_LOCATION,
            Manifest.permission.CAMERA
        )
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) {
            perms.add(Manifest.permission.BLUETOOTH_SCAN)
            perms.add(Manifest.permission.BLUETOOTH_CONNECT)
        }
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
            perms.add(Manifest.permission.POST_NOTIFICATIONS)
        }

        val needed = perms.filter {
            checkSelfPermission(it) != PackageManager.PERMISSION_GRANTED
        }

        if (needed.isNotEmpty()) {
            requestPermissions(needed.toTypedArray(), REQ_PERMISSIONS)
        } else {
            startCompanionService()
        }
    }

    override fun onRequestPermissionsResult(requestCode: Int, permissions: Array<out String>, grantResults: IntArray) {
        super.onRequestPermissionsResult(requestCode, permissions, grantResults)
        if (requestCode == REQ_PERMISSIONS) {
            startCompanionService()
        }
    }

    private fun startCompanionService() {
        val intent = Intent(this, CompanionService::class.java)
        startForegroundService(intent)
        serviceRunning = true
        statusText.text = "Server running on port ${CompanionService.PORT}\n\nEndpoints:\n" +
            "  GET  /health\n" +
            "  GET  /ble/scan?timeout=5\n" +
            "  POST /ble/connect\n" +
            "  POST /ble/disconnect\n" +
            "  GET  /ble/services?handle=...\n" +
            "  POST /ble/read\n" +
            "  POST /ble/write\n" +
            "  POST /ble/notify\n" +
            "  GET  /camera/capture\n" +
            "  POST /audio/play\n" +
            "  POST /audio/stop\n" +
            "  GET  /audio/status"
        toggleButton.text = "Stop Server"
    }

    private fun stopCompanionService() {
        val intent = Intent(this, CompanionService::class.java)
        stopService(intent)
        serviceRunning = false
        statusText.text = "Server stopped"
        toggleButton.text = "Start Server"
    }

    companion object {
        private const val REQ_PERMISSIONS = 1001
    }
}
