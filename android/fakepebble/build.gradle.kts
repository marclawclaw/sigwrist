// Pretends to be the Pebble app with a connected watch, for tests. Only built with FAKE_PEBBLE=1.
plugins { id("com.android.application") }

android {
    namespace = "org.signalpebble.fake"
    compileSdk = 37
    defaultConfig { applicationId = "org.signalpebble.fake"; minSdk = 26; targetSdk = 36 }
    compileOptions { sourceCompatibility = JavaVersion.VERSION_17; targetCompatibility = JavaVersion.VERSION_17 }
}

dependencies { implementation("io.rebble.pebblekit2:server:1.3.2") }
