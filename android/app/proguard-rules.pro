# gomobile: native code calls these classes and methods by name through JNI
-keep class go.** { *; }
-keep class com.veepeeen.gocore.** { *; }
-keep class * implements com.veepeeen.gocore.vpncore.TunBuilder { *; }
-keep class * implements com.veepeeen.gocore.vpncore.EventSink { *; }
-dontwarn go.**
