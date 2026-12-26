import java.util.Properties

plugins {
    alias(libs.plugins.android.application)
    alias(libs.plugins.kotlin.compose)
}

// Signing of the release build. The key and its passwords are not in this repository. The file
// local.properties, which is not in git, names a file that holds them:
//   signing.properties=C:/path/to/keystore.properties
// That file has the lines storeFile, storePassword, keyAlias and keyPassword. A storeFile that is
// not a full path is looked for next to it. Without the entry a release build stays unsigned.
val releaseKey: Properties? = run {
    val local = Properties()
    rootProject.file("local.properties").takeIf { it.exists() }?.inputStream()?.use { local.load(it) }
    val named = local.getProperty("signing.properties")?.trim().orEmpty()
    val f = if (named.isEmpty()) null else File(named)
    if (f == null || !f.exists()) null else Properties().apply { f.inputStream().use { load(it) }; setProperty("_folder", f.parentFile.absolutePath) }
}

android {
    namespace = "app.caduceus"
    compileSdk = 36

    defaultConfig {
        applicationId = "app.caduceus"
        minSdk = 26
        targetSdk = 36
        versionCode = 24
        versionName = "0.1.21"
        // Only the processor types the link library is built for: 64-bit phones and the emulator.
        ndk { abiFilters += listOf("arm64-v8a", "x86_64") }
    }

    signingConfigs {
        releaseKey?.let { key ->
            create("release") {
                storeFile = File(key.getProperty("storeFile")).let { if (it.isAbsolute) it else File(key.getProperty("_folder"), it.path) }
                storePassword = key.getProperty("storePassword")
                keyAlias = key.getProperty("keyAlias")
                keyPassword = key.getProperty("keyPassword")
            }
        }
    }

    buildTypes {
        // The build to publish: small like the "slim" one, not open to a debugger, and signed with
        // the release key. Build it for phones with
        //   gradlew :app:assembleRelease -Pslim=arm64-v8a
        // A phone that holds a debug or slim build refuses it: the signature differs, so the app
        // has to be removed first, and the phone paired again.
        release {
            isMinifyEnabled = true
            isShrinkResources = true
            proguardFiles(getDefaultProguardFile("proguard-android-optimize.txt"), "proguard-rules.pro")
            if (releaseKey != null) signingConfig = signingConfigs.getByName("release")
        }
        // A small build of the same app, for sending around: unused code is left out and the link
        // library is packed. Build it for one processor type with
        //   gradlew :app:assembleSlim -Pslim=arm64-v8a
        // It is signed like the debug build, so it installs over it and keeps the app's data.
        create("slim") {
            initWith(getByName("debug"))
            isMinifyEnabled = true
            isShrinkResources = true
            proguardFiles(getDefaultProguardFile("proguard-android-optimize.txt"), "proguard-rules.pro")
            matchingFallbacks += listOf("debug")
        }
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }

    buildFeatures {
        buildConfig = true
        compose = true
    }

    // The check of a release build needs files that are not in the local Gradle cache, and this
    // build is made without internet. "gradlew :app:lintDebug" still runs the checks when wanted.
    lint {
        checkReleaseBuilds = false
    }

    packaging {
        // The link code is one native library per processor type, built by build-native.sh.
        // With -Pslim=TYPE only that type is packed, and compressed.
        val slim = project.findProperty("slim") as String?
        jniLibs.useLegacyPackaging = slim != null
        if (slim != null) jniLibs.excludes += listOf("arm64-v8a", "x86_64").filter { it != slim }.map { "lib/$it/**" }
    }
}

dependencies {
    implementation(libs.androidx.core.ktx)
    implementation(libs.androidx.activity.compose)
    implementation(platform(libs.androidx.compose.bom))
    implementation(libs.androidx.compose.ui)
    implementation(libs.androidx.compose.foundation)
    implementation(libs.androidx.compose.material3)
    implementation(libs.androidx.compose.material.icons)
    implementation(libs.kotlinx.coroutines.android)
    implementation(libs.androidx.lifecycle.viewmodel.compose)
    implementation(libs.zxing.core)
}

// Versions pinned to what the local Gradle cache holds, so the build needs no internet here.
dependencies {
    constraints {
        implementation("androidx.annotation:annotation:1.8.1")
        implementation("androidx.collection:collection:1.4.4")
    }
}
