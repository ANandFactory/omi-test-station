package com.anandfactory.instrument.core

data class InstrumentStatus(
    val state: State,
    val detail: String = ""
) {
    enum class State { IDLE, STARTING, ACTIVE, ERROR }
}
