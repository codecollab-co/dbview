#!/bin/sh
# Builds build/dbview-bridge.jar (Java 17 bytecode, no dependencies). Needs a JDK 17+; set JAVA_HOME or have javac on PATH.
set -eu
cd "$(dirname "$0")"
JAVAC=javac; JAR=jar
if [ -n "${JAVA_HOME:-}" ]; then JAVAC="$JAVA_HOME/bin/javac"; JAR="$JAVA_HOME/bin/jar"; fi
rm -rf build/classes && mkdir -p build/classes
"$JAVAC" --release 17 -Xlint:all -d build/classes src/dbview/bridge/*.java
"$JAR" --create --file build/dbview-bridge.jar --main-class dbview.bridge.Main -C build/classes .
echo "built $(pwd)/build/dbview-bridge.jar"
