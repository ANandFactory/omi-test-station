package com.anandfactory.instrument

import android.Manifest
import android.app.Activity
import android.content.Intent
import android.content.pm.PackageManager
import android.graphics.Color
import android.graphics.Typeface
import android.os.Build
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.view.Gravity
import android.view.View
import android.widget.Button
import android.widget.LinearLayout
import android.widget.ScrollView
import android.widget.TextView

class MainActivity : Activity() {
    private var serviceRunning = false
    private lateinit var statusText: TextView
    private lateinit var toggleButton: Button
    private lateinit var instrumentsContainer: LinearLayout
    private val handler = Handler(Looper.getMainLooper())

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)

        val root = ScrollView(this).apply {
            setBackgroundColor(Color.WHITE)
        }

        val layout = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(48, 48, 48, 48)
        }

        val header = TextView(this).apply {
            text = "Omi MFG"
            textSize = 28f
            typeface = Typeface.DEFAULT_BOLD
            setTextColor(Color.BLACK)
            gravity = Gravity.CENTER
        }
        layout.addView(header)

        val subtitle = TextView(this).apply {
            text = "by anandfactory.com"
            textSize = 14f
            setTextColor(Color.GRAY)
            gravity = Gravity.CENTER
            setPadding(0, 4, 0, 32)
        }
        layout.addView(subtitle)

        statusText = TextView(this).apply {
            text = "Starting..."
            textSize = 14f
            typeface = Typeface.MONOSPACE
            setTextColor(Color.DKGRAY)
            setPadding(0, 0, 0, 16)
        }
        layout.addView(statusText)

        toggleButton = Button(this).apply {
            text = "Stop Server"
            setOnClickListener {
                if (serviceRunning) {
                    stopInstrumentService()
                } else {
                    requestPermissionsAndStart()
                }
            }
        }
        layout.addView(toggleButton)

        val divider = View(this).apply {
            setBackgroundColor(Color.LTGRAY)
            layoutParams = LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT, 2
            ).apply { setMargins(0, 24, 0, 24) }
        }
        layout.addView(divider)

        val instrumentsLabel = TextView(this).apply {
            text = "Instruments"
            textSize = 18f
            typeface = Typeface.DEFAULT_BOLD
            setTextColor(Color.BLACK)
            setPadding(0, 0, 0, 12)
        }
        layout.addView(instrumentsLabel)

        instrumentsContainer = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
        }
        layout.addView(instrumentsContainer)

        val footer = TextView(this).apply {
            text = "v${BuildConfig.VERSION_NAME} • anandfactory.com"
            textSize = 12f
            setTextColor(Color.GRAY)
            gravity = Gravity.CENTER
            setPadding(0, 32, 0, 0)
        }
        layout.addView(footer)

        root.addView(layout)
        setContentView(root)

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
            startInstrumentService()
        }
    }

    override fun onRequestPermissionsResult(requestCode: Int, permissions: Array<out String>, grantResults: IntArray) {
        super.onRequestPermissionsResult(requestCode, permissions, grantResults)
        if (requestCode == REQ_PERMISSIONS) {
            startInstrumentService()
        }
    }

    private fun startInstrumentService() {
        val intent = Intent(this, InstrumentService::class.java)
        startForegroundService(intent)
        serviceRunning = true
        toggleButton.text = "Stop Server"
        updateStatus()
    }

    private fun stopInstrumentService() {
        val intent = Intent(this, InstrumentService::class.java)
        stopService(intent)
        serviceRunning = false
        statusText.text = "Server stopped"
        toggleButton.text = "Start Server"
        instrumentsContainer.removeAllViews()
    }

    private fun updateStatus() {
        statusText.text = "Port ${InstrumentService.PORT} • Running"

        instrumentsContainer.removeAllViews()

        val instruments = listOf(
            Triple("BLE Scanner", "ble", "📶"),
            Triple("Camera", "camera", "📷"),
            Triple("Audio Player", "audio", "🔊")
        )

        for ((name, _, icon) in instruments) {
            val card = LinearLayout(this).apply {
                orientation = LinearLayout.HORIZONTAL
                setPadding(16, 16, 16, 16)
                setBackgroundColor(0xFFF5F5F5.toInt())
                layoutParams = LinearLayout.LayoutParams(
                    LinearLayout.LayoutParams.MATCH_PARENT,
                    LinearLayout.LayoutParams.WRAP_CONTENT
                ).apply { setMargins(0, 0, 0, 8) }
            }

            val iconText = TextView(this).apply {
                text = icon
                textSize = 24f
                setPadding(0, 0, 16, 0)
            }
            card.addView(iconText)

            val info = LinearLayout(this).apply {
                orientation = LinearLayout.VERTICAL
                layoutParams = LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f)
            }

            val nameText = TextView(this).apply {
                text = name
                textSize = 16f
                typeface = Typeface.DEFAULT_BOLD
                setTextColor(Color.BLACK)
            }
            info.addView(nameText)

            val stateText = TextView(this).apply {
                text = "Active"
                textSize = 12f
                setTextColor(0xFF4CAF50.toInt())
            }
            info.addView(stateText)

            card.addView(info)
            instrumentsContainer.addView(card)
        }
    }

    companion object {
        private const val REQ_PERMISSIONS = 1001
    }
}
