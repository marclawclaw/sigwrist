plugins { id("com.android.application") }

android {
    namespace = "org.sigwrist"
    compileSdk = 37
    defaultConfig {
        applicationId = "org.sigwrist"
        minSdk = 26
        targetSdk = 36
        // 1.2.3 becomes 10203: phones only accept rising numbers
        versionName = System.getenv("VERSION") ?: "0.0.0"
        versionCode = versionName!!.split(".").fold(0) { n, part -> n * 100 + part.toInt() }.coerceAtLeast(1)
        buildConfigField("String", "WATCHAPP_UUID", "\"acb94093-68c2-4255-b87e-0c3da71dfeae\"")
    }
    buildFeatures { buildConfig = true }
    // Every version must be signed with the same key, or phones refuse the update. See README.md.
    val key = System.getenv("SIGNING_KEYSTORE")
    if (key != null) {
        signingConfigs.create("own") {
            storeFile = file(key)
            storePassword = System.getenv("SIGNING_PASSWORD")
            keyAlias = "signalpebble" // the first name of this app; the key was made with it
            keyPassword = System.getenv("SIGNING_PASSWORD")
        }
    }
    buildTypes {
        release {
            isMinifyEnabled = false
            signingConfig = signingConfigs.findByName("own") ?: signingConfigs.getByName("debug")
        }
    }
    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }
    testOptions { unitTests.isReturnDefaultValues = true }
}

dependencies {
    implementation("io.rebble.pebblekit2:client:1.3.2")
    implementation("com.squareup.okhttp3:okhttp:5.5.1")
    implementation("androidx.core:core-ktx:1.17.0")
    implementation("org.jetbrains.kotlinx:kotlinx-coroutines-android:1.10.2")
    testImplementation("junit:junit:4.13.2")
}
