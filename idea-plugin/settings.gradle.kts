// Maven Central rate-limits GitHub runners (HTTP 429 killed several release
// runs; the Plugin Portal redirects jars there too), so Google's mirror of
// Central is asked first. It answers 404 for what it lacks (the plugin marker),
// and Gradle then moves on to the next repository.
pluginManagement {
    repositories {
        maven("https://maven-central.storage-download.googleapis.com/maven2/")
        gradlePluginPortal()
        mavenCentral()
    }
}

rootProject.name = "ai-sessions-dashboard"
