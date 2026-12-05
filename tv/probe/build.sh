#!/bin/bash
# Сборка пробного APK без Gradle: aapt2 → javac → d8 → zipalign → apksigner.
# Запуск: SDK=/путь/к/android-sdk bash build.sh   (нужен JDK 17)
set -euo pipefail
cd "$(dirname "$0")"
BT=$SDK/build-tools/34.0.0
JAR=$SDK/platforms/android-34/android.jar
KS=${KEYSTORE:-../vexel-tv.keystore}
rm -rf build && mkdir -p build/classes build/dex
$BT/aapt2 compile --dir res -o build/res.zip
$BT/aapt2 link -I $JAR --manifest AndroidManifest.xml -o build/base.apk build/res.zip --java build/gen
javac -source 8 -target 8 -Xlint:-options -bootclasspath $JAR -classpath $BT/core-lambda-stubs.jar -d build/classes $(find src build/gen -name '*.java')
$BT/d8 --min-api 21 --lib $JAR --output build/dex $(find build/classes -name '*.class')
cp build/base.apk build/unsigned.apk
(cd build/dex && $BT/aapt add ../unsigned.apk classes.dex >/dev/null)
$BT/zipalign -f 4 build/unsigned.apk build/aligned.apk
[ -f "$KS" ] || keytool -genkeypair -keystore "$KS" -storepass vexeltv -keypass vexeltv -alias vexel -keyalg RSA -keysize 2048 -validity 10000 -dname "CN=Vexel"
$BT/apksigner sign --ks "$KS" --ks-pass pass:vexeltv --out vexel-tv-probe.apk build/aligned.apk
echo "готово: $(pwd)/vexel-tv-probe.apk"
