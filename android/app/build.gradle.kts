plugins {
    id("com.android.application")
    id("org.jetbrains.kotlin.android")
    id("org.jetbrains.kotlin.plugin.compose")
}

// VERSION_CODE / VERSION_NAME can be overridden by CI (-PversionCode=...)
val vCode = (project.findProperty("versionCode") as String?)?.toIntOrNull() ?: 140
val vName = (project.findProperty("versionName") as String?) ?: "1.4.0"

android {
    namespace = "com.veepeeen.app"
    compileSdk = 35

    defaultConfig {
        applicationId = "com.veepeeen.app"
        minSdk = 24
        targetSdk = 34
        versionCode = vCode
        versionName = vName
    }

    signingConfigs {
        create("release") {
            // Self-made signing key kept in the (private) repo so every build can update the last one.
            storeFile = rootProject.file("keystore/veepeeen-release.p12")
            storeType = "pkcs12"
            storePassword = "veepeeen"
            keyAlias = "veepeeen"
            keyPassword = "veepeeen"
        }
    }

    buildTypes {
        release {
            isMinifyEnabled = true
            isShrinkResources = true
            proguardFiles(getDefaultProguardFile("proguard-android-optimize.txt"), "proguard-rules.pro")
            signingConfig = signingConfigs.getByName("release")
        }
        debug {
            signingConfig = signingConfigs.getByName("release")
        }
    }

    splits {
        abi {
            isEnable = true
            reset()
            include("arm64-v8a", "armeabi-v7a")
            isUniversalApk = true
        }
    }

    packaging {
        // compress the Go library inside the APK: a much smaller download
        jniLibs { useLegacyPackaging = true }
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }
    kotlinOptions { jvmTarget = "17" }
    buildFeatures { compose = true }
}

dependencies {
    // gomobile AAR: VeePeeEn core + sing-box (built by .github/workflows/android.yml)
    implementation(files("libs/vpncore.aar"))

    val composeBom = platform("androidx.compose:compose-bom:2024.12.01")
    implementation(composeBom)
    implementation("androidx.core:core-ktx:1.13.1")
    implementation("androidx.activity:activity-compose:1.9.3")
    implementation("androidx.lifecycle:lifecycle-runtime-compose:2.8.7")
    implementation("androidx.lifecycle:lifecycle-runtime-ktx:2.8.7")
    implementation("androidx.compose.ui:ui")
    implementation("androidx.compose.foundation:foundation")
    implementation("androidx.compose.material3:material3")
    implementation("androidx.compose.material:material-icons-core")
    implementation("org.jetbrains.kotlinx:kotlinx-coroutines-android:1.8.1")
}
