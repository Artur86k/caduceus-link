//go:build android

// Command libcaduceus is the native library inside the Android app: "libcaduceus.so".
//
// It is deliberately tiny. The app calls two functions that carry plain bytes of JSON text, plus
// two that carry sound for voice conversations. Everything else happens in internal/bridge and
// internal/core, which are ordinary Go tested on a computer.
// Bytes are used instead of Java strings because JNI strings are not standard UTF-8.
//
// Build (see android/build-native.sh):
//
//	GOOS=android GOARCH=arm64 CGO_ENABLED=1 CC=<NDK clang> go build -buildmode=c-shared -o libcaduceus.so ./cmd/libcaduceus
package main

/*
#include <jni.h>

static jsize arrLen(JNIEnv* env, jbyteArray a) { return (*env)->GetArrayLength(env, a); }

static void arrGet(JNIEnv* env, jbyteArray a, jsize n, void* dst) {
	(*env)->GetByteArrayRegion(env, a, 0, n, (jbyte*)dst);
}

static jbyteArray arrNew(JNIEnv* env, const void* src, jsize n) {
	jbyteArray a = (*env)->NewByteArray(env, n);
	if (a != NULL && n > 0) {
		(*env)->SetByteArrayRegion(env, a, 0, n, (const jbyte*)src);
	}
	return a;
}
*/
import "C"

import (
	"time"
	"unsafe"

	"caduceus/internal/bridge"
)

var link = bridge.New()

func fromJava(env *C.JNIEnv, a C.jbyteArray) []byte {
	if a == 0 {
		return nil
	}
	n := C.arrLen(env, a)
	buf := make([]byte, int(n))
	if n > 0 {
		C.arrGet(env, a, n, unsafe.Pointer(&buf[0]))
	}
	return buf
}

func toJava(env *C.JNIEnv, data []byte) C.jbyteArray {
	if len(data) == 0 {
		return C.arrNew(env, nil, 0)
	}
	return C.arrNew(env, unsafe.Pointer(&data[0]), C.jsize(len(data)))
}

// Java: app.caduceus.Native.call(byte[] request) -> byte[] answer

//export Java_app_caduceus_Native_call
func Java_app_caduceus_Native_call(env *C.JNIEnv, _ C.jobject, req C.jbyteArray) C.jbyteArray {
	return toJava(env, link.Handle(fromJava(env, req)))
}

// Java: app.caduceus.Native.nextEvent(int timeoutMs) -> byte[] event, or null when nothing happened

//export Java_app_caduceus_Native_nextEvent
func Java_app_caduceus_Native_nextEvent(env *C.JNIEnv, _ C.jobject, timeoutMs C.jint) C.jbyteArray {
	ev, ok := link.NextEvent(time.Duration(timeoutMs) * time.Millisecond)
	if !ok {
		return 0
	}
	return toJava(env, []byte(ev))
}

// Java: app.caduceus.Native.nextAudio(int timeoutMs) -> byte[] sound to play, or null when there is none

//export Java_app_caduceus_Native_nextAudio
func Java_app_caduceus_Native_nextAudio(env *C.JNIEnv, _ C.jobject, timeoutMs C.jint) C.jbyteArray {
	pcm, ok := link.NextAudio(time.Duration(timeoutMs) * time.Millisecond)
	if !ok {
		return 0
	}
	return toJava(env, pcm)
}

// Java: app.caduceus.Native.pushAudio(byte[] pcm): microphone sound for the conversation

//export Java_app_caduceus_Native_pushAudio
func Java_app_caduceus_Native_pushAudio(env *C.JNIEnv, _ C.jobject, pcm C.jbyteArray) {
	link.PushAudio(fromJava(env, pcm))
}

// Java: app.caduceus.Native.pushPlayed(byte[] pcm, int rate): the sound being given to the loudspeaker

//export Java_app_caduceus_Native_pushPlayed
func Java_app_caduceus_Native_pushPlayed(env *C.JNIEnv, _ C.jobject, pcm C.jbyteArray, rate C.jint) {
	link.PushPlayed(fromJava(env, pcm), int(rate))
}

func main() {}
