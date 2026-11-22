package com.anandfactory.instrument.instruments.audio

import android.media.AudioAttributes
import android.media.MediaPlayer
import android.util.Log
import java.io.File

class AudioPlayer {
    private var player: MediaPlayer? = null
    @Volatile private var looping = false

    fun play(path: String, loop: Boolean = false) {
        stop()
        val file = File(path)
        if (!file.exists()) throw IllegalArgumentException("File not found: $path")

        looping = loop
        player = MediaPlayer().apply {
            setAudioAttributes(
                AudioAttributes.Builder()
                    .setUsage(AudioAttributes.USAGE_MEDIA)
                    .setContentType(AudioAttributes.CONTENT_TYPE_MUSIC)
                    .build()
            )
            setDataSource(file.absolutePath)
            isLooping = loop
            prepare()
            start()
        }
        Log.i(TAG, "Playing $path (loop=$loop)")
    }

    fun stop() {
        player?.let {
            try {
                if (it.isPlaying) it.stop()
                it.release()
            } catch (e: Exception) {
                Log.w(TAG, "Stop error: ${e.message}")
            }
        }
        player = null
        looping = false
    }

    fun isPlaying(): Boolean = player?.isPlaying == true

    companion object {
        private const val TAG = "ANFAudioPlayer"
    }
}
