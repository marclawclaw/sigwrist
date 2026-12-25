# Builds the Android app without anything installed on the host: android/build.sh
FROM eclipse-temurin:21-jdk
RUN apt-get update && apt-get install -y --no-install-recommends unzip curl && rm -rf /var/lib/apt/lists/*
ENV ANDROID_HOME=/opt/android GRADLE_VERSION=9.9.4
RUN curl -sSfLo /tmp/g.zip https://services.gradle.org/distributions/gradle-$GRADLE_VERSION-bin.zip \
	&& echo "b2e9488498a2495d12f499d55c9a16fc48b1961ef051d384e13276e333de9f9b  /tmp/g.zip" | sha256sum -c - && unzip -q /tmp/g.zip -d /opt && rm /tmp/g.zip \
	&& ln -s /opt/gradle-$GRADLE_VERSION/bin/gradle /usr/local/bin/gradle
RUN curl -sSfLo /tmp/t.zip https://dl.google.com/android/repository/commandlinetools-linux-13114758_latest.zip \
	&& echo "7ec965280a073311c339e571cd5de778b9975026cfcbe79f2b1cdcb1e15317ee  /tmp/t.zip" | sha256sum -c - \
	&& mkdir -p $ANDROID_HOME/cmdline-tools && unzip -q /tmp/t.zip -d $ANDROID_HOME/cmdline-tools && mv $ANDROID_HOME/cmdline-tools/cmdline-tools $ANDROID_HOME/cmdline-tools/latest && rm /tmp/t.zip \
	&& yes | $ANDROID_HOME/cmdline-tools/latest/bin/sdkmanager --licenses >/dev/null \
	&& $ANDROID_HOME/cmdline-tools/latest/bin/sdkmanager "platforms;android-37.0" "build-tools;36.0.0" "build-tools;37.0.0" "platform-tools" >/dev/null
WORKDIR /src
