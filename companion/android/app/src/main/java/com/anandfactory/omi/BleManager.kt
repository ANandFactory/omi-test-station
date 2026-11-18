package com.anandfactory.omi

import android.annotation.SuppressLint
import android.bluetooth.*
import android.bluetooth.le.ScanCallback
import android.bluetooth.le.ScanResult
import android.bluetooth.le.ScanSettings
import android.content.Context
import android.util.Log
import java.util.UUID
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit

@SuppressLint("MissingPermission")
class BleManager(private val context: Context) {
    private val bluetoothManager = context.getSystemService(Context.BLUETOOTH_SERVICE) as BluetoothManager
    private val adapter = bluetoothManager.adapter
    private val connections = ConcurrentHashMap<String, GattConnection>()
    private var handleCounter = 0

    data class ScanDevice(val address: String, val name: String, val rssi: Int)
    data class BleService(val uuid: String, val characteristics: List<BleCharacteristic>)
    data class BleCharacteristic(val uuid: String, val properties: List<String>)
    data class ConnectResult(val handle: String, val mtu: Int)
    data class NotificationData(val uuid: String, val data: ByteArray)

    fun interface NotificationListener {
        fun onNotification(handle: String, uuid: String, data: ByteArray)
    }

    private val notificationListeners = ConcurrentHashMap<String, MutableList<NotificationListener>>()

    companion object {
        private const val TAG = "OmiBleManager"

        fun decodeProperties(props: Int): List<String> {
            val names = mutableListOf<String>()
            if (props and 0x01 != 0) names.add("broadcast")
            if (props and 0x02 != 0) names.add("read")
            if (props and 0x04 != 0) names.add("write_no_response")
            if (props and 0x08 != 0) names.add("write")
            if (props and 0x10 != 0) names.add("notify")
            if (props and 0x20 != 0) names.add("indicate")
            if (props and 0x40 != 0) names.add("signed_write")
            if (props and 0x80 != 0) names.add("extended")
            return names
        }
    }

    fun scan(timeoutSeconds: Int): List<ScanDevice> {
        val scanner = adapter.bluetoothLeScanner
            ?: throw IllegalStateException("BLE scanner not available — is Bluetooth enabled?")

        val devices = ConcurrentHashMap<String, ScanDevice>()
        val latch = CountDownLatch(1)

        val callback = object : ScanCallback() {
            override fun onScanResult(callbackType: Int, result: ScanResult) {
                val addr = result.device.address
                val name = result.scanRecord?.deviceName ?: result.device.name ?: ""
                devices[addr] = ScanDevice(addr, name, result.rssi)
            }
            override fun onScanFailed(errorCode: Int) {
                Log.e(TAG, "Scan failed: $errorCode")
                latch.countDown()
            }
        }

        val settings = ScanSettings.Builder()
            .setScanMode(ScanSettings.SCAN_MODE_LOW_LATENCY)
            .build()

        scanner.startScan(null, settings, callback)
        latch.await(timeoutSeconds.toLong(), TimeUnit.SECONDS)
        scanner.stopScan(callback)

        return devices.values.toList()
    }

    fun connect(address: String): ConnectResult {
        val device = adapter.getRemoteDevice(address)

        // Clear cached bond/GATT data — after firmware reflash, Android
        // caches stale GATT handles that cause service discovery to fail
        try {
            device.javaClass.getMethod("removeBond").invoke(device)
            Thread.sleep(200)
        } catch (_: Exception) {}

        val conn = GattConnection()
        val gatt = device.connectGatt(context, false, conn.callback, BluetoothDevice.TRANSPORT_LE)
        conn.gatt = gatt

        // Clear GATT cache via hidden refresh() API
        try {
            gatt.javaClass.getMethod("refresh").invoke(gatt)
        } catch (_: Exception) {}

        if (!conn.connectLatch.await(15, TimeUnit.SECONDS)) {
            gatt.close()
            throw RuntimeException("Connection timeout to $address")
        }
        if (conn.connectionState != BluetoothGatt.STATE_CONNECTED) {
            gatt.close()
            throw RuntimeException("Connection failed to $address (state=${conn.connectionState})")
        }

        gatt.requestMtu(247)
        conn.mtuLatch.await(5, TimeUnit.SECONDS)

        // Brief settle after MTU exchange — removeBond() + refresh() can leave
        // the GATT stack busy, causing the first discoverServices() to fail
        Thread.sleep(500)

        val handle = "conn_${++handleCounter}"
        connections[handle] = conn
        return ConnectResult(handle, conn.mtu)
    }

    fun disconnect(handle: String) {
        notificationListeners.remove(handle)
        val conn = connections.remove(handle) ?: return
        conn.gatt?.disconnect()
        conn.gatt?.close()
    }

    fun discoverServices(handle: String): List<BleService> {
        val conn = connections[handle] ?: throw RuntimeException("Unknown handle: $handle")
        val gatt = conn.gatt ?: throw RuntimeException("No GATT for $handle")

        // If services are already cached (e.g., from auto-discovery), return them
        if (gatt.services.isNotEmpty()) {
            Log.i(TAG, "Using ${gatt.services.size} cached services for $handle")
            return gatt.services.map { svc ->
                BleService(
                    uuid = svc.uuid.toString(),
                    characteristics = svc.characteristics.map { c ->
                        BleCharacteristic(uuid = c.uuid.toString(), properties = decodeProperties(c.properties))
                    }
                )
            }
        }

        // Retry service discovery — discoverServices() returns false if GATT is busy
        for (attempt in 1..3) {
            conn.servicesLatch = CountDownLatch(1)
            val started = gatt.discoverServices()
            if (!started) {
                Log.w(TAG, "discoverServices() returned false (attempt $attempt/3), retrying after delay...")
                Thread.sleep(1000)
                continue
            }
            if (conn.servicesLatch!!.await(10, TimeUnit.SECONDS)) {
                break
            }
            Log.w(TAG, "Service discovery timeout (attempt $attempt/3)")
        }

        if (gatt.services.isEmpty()) {
            throw RuntimeException("Service discovery failed — no services found after 3 attempts")
        }

        return gatt.services.map { svc ->
            BleService(
                uuid = svc.uuid.toString(),
                characteristics = svc.characteristics.map { c ->
                    BleCharacteristic(uuid = c.uuid.toString(), properties = decodeProperties(c.properties))
                }
            )
        }
    }

    fun readCharacteristic(handle: String, uuid: String): ByteArray {
        val conn = connections[handle] ?: throw RuntimeException("Unknown handle: $handle")
        val gatt = conn.gatt ?: throw RuntimeException("No GATT for $handle")
        val char = findCharacteristic(gatt, uuid) ?: throw RuntimeException("Characteristic $uuid not found")

        conn.readLatch = CountDownLatch(1)
        conn.readData = null
        gatt.readCharacteristic(char)
        if (!conn.readLatch!!.await(5, TimeUnit.SECONDS)) {
            throw RuntimeException("Read timeout for $uuid")
        }
        return conn.readData ?: ByteArray(0)
    }

    fun writeCharacteristic(handle: String, uuid: String, data: ByteArray) {
        val conn = connections[handle] ?: throw RuntimeException("Unknown handle: $handle")
        val gatt = conn.gatt ?: throw RuntimeException("No GATT for $handle")
        val char = findCharacteristic(gatt, uuid) ?: throw RuntimeException("Characteristic $uuid not found")

        conn.writeLatch = CountDownLatch(1)
        char.value = data
        char.writeType = if (char.properties and BluetoothGattCharacteristic.PROPERTY_WRITE_NO_RESPONSE != 0) {
            BluetoothGattCharacteristic.WRITE_TYPE_NO_RESPONSE
        } else {
            BluetoothGattCharacteristic.WRITE_TYPE_DEFAULT
        }
        gatt.writeCharacteristic(char)
        if (!conn.writeLatch!!.await(5, TimeUnit.SECONDS)) {
            throw RuntimeException("Write timeout for $uuid")
        }
    }

    fun enableNotifications(handle: String, uuid: String) {
        val conn = connections[handle] ?: throw RuntimeException("Unknown handle: $handle")
        val gatt = conn.gatt ?: throw RuntimeException("No GATT for $handle")
        val char = findCharacteristic(gatt, uuid) ?: throw RuntimeException("Characteristic $uuid not found")

        gatt.setCharacteristicNotification(char, true)
        val cccd = char.getDescriptor(UUID.fromString("00002902-0000-1000-8000-00805f9b34fb"))
        if (cccd != null) {
            cccd.value = BluetoothGattDescriptor.ENABLE_NOTIFICATION_VALUE
            gatt.writeDescriptor(cccd)
        }
    }

    fun addNotificationListener(handle: String, listener: NotificationListener) {
        notificationListeners.getOrPut(handle) { mutableListOf() }.add(listener)
    }

    fun removeNotificationListener(handle: String, listener: NotificationListener) {
        notificationListeners[handle]?.remove(listener)
    }

    private fun dispatchNotification(handle: String, uuid: String, data: ByteArray) {
        notificationListeners[handle]?.forEach { it.onNotification(handle, uuid, data) }
    }

    private fun findCharacteristic(gatt: BluetoothGatt, uuid: String): BluetoothGattCharacteristic? {
        val target = UUID.fromString(uuid)
        for (svc in gatt.services) {
            for (char in svc.characteristics) {
                if (char.uuid == target) return char
            }
        }
        return null
    }

    fun closeAll() {
        for ((handle, conn) in connections) {
            try {
                conn.gatt?.disconnect()
                conn.gatt?.close()
            } catch (e: Exception) {
                Log.e(TAG, "Error closing $handle", e)
            }
        }
        connections.clear()
    }

    private inner class GattConnection {
        var gatt: BluetoothGatt? = null
        var connectionState = -1
        var mtu = 23
        val connectLatch = CountDownLatch(1)
        val mtuLatch = CountDownLatch(1)
        var servicesLatch: CountDownLatch? = null
        var readLatch: CountDownLatch? = null
        var readData: ByteArray? = null
        var writeLatch: CountDownLatch? = null

        val callback = object : BluetoothGattCallback() {
            override fun onConnectionStateChange(gatt: BluetoothGatt, status: Int, newState: Int) {
                connectionState = newState
                if (newState == BluetoothGatt.STATE_CONNECTED || newState == BluetoothGatt.STATE_DISCONNECTED) {
                    connectLatch.countDown()
                }
                if (newState == BluetoothGatt.STATE_DISCONNECTED) {
                    val handle = connections.entries.find { it.value === this@GattConnection }?.key
                    if (handle != null) connections.remove(handle)
                }
            }

            override fun onMtuChanged(gatt: BluetoothGatt, mtu: Int, status: Int) {
                if (status == BluetoothGatt.GATT_SUCCESS) {
                    this@GattConnection.mtu = mtu
                }
                mtuLatch.countDown()
            }

            override fun onServicesDiscovered(gatt: BluetoothGatt, status: Int) {
                servicesLatch?.countDown()
            }

            override fun onCharacteristicRead(gatt: BluetoothGatt, characteristic: BluetoothGattCharacteristic, status: Int) {
                if (status == BluetoothGatt.GATT_SUCCESS) {
                    readData = characteristic.value
                }
                readLatch?.countDown()
            }

            override fun onCharacteristicWrite(gatt: BluetoothGatt, characteristic: BluetoothGattCharacteristic, status: Int) {
                writeLatch?.countDown()
            }

            override fun onCharacteristicChanged(gatt: BluetoothGatt, characteristic: BluetoothGattCharacteristic) {
                val data = characteristic.value ?: return
                val handle = connections.entries.find { it.value === this@GattConnection }?.key ?: return
                dispatchNotification(handle, characteristic.uuid.toString(), data.copyOf())
            }
        }
    }

}
