# Rules for the "slim" build. Names are kept as they are: the link library finds the methods of
# app.caduceus.Native by name, and readable names keep crash reports useful.
-dontobfuscate
-keep class app.caduceus.Native { *; }
-keepclasseswithmembernames class * { native <methods>; }
