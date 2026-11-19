package com.veepeeen.app

import android.app.Application

class VeePeeEnApp : Application() {
    override fun onCreate() {
        super.onCreate()
        Core.init(this)
    }
}
