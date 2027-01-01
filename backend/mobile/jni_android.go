package main

/*
#include <jni.h>
static int length(JNIEnv *env, jbyteArray a) {
    return (*env)->GetArrayLength(env, a);
}
static void get(JNIEnv *env, jbyteArray a, int n, void *p) {
    (*env)->GetByteArrayRegion(env, a, 0, n, p);
}
static void put(JNIEnv *env, jbyteArray a, int n, void *p) {
    (*env)->SetByteArrayRegion(env, a, 0, n, p);
}
static jbyteArray array(JNIEnv *env, int n) {
    return (*env)->NewByteArray(env, n);
}
*/
import "C"

import (
	"context"
	"encoding/json"
	"os"
	"runtime/cgo"
	"sync/atomic"
	"unsafe"
)

var running atomic.Pointer[backend]

func decode(env *C.JNIEnv, array C.jbyteArray, value any) error {
	data := make([]byte, int(C.length(env, array)))
	C.get(env, array, C.int(len(data)), unsafe.Pointer(unsafe.SliceData(data)))
	return json.Unmarshal(data, value)
}

func result(env *C.JNIEnv, data []byte) C.jbyteArray {
	array := C.array(env, C.int(len(data)))
	if len(data) > 0 {
		C.put(env, array, C.int(len(data)), unsafe.Pointer(&data[0]))
	}
	return array
}

//export Java_one_jiri_easyfile_Backend_start
func Java_one_jiri_easyfile_Backend_start(env *C.JNIEnv, _ C.jclass, input C.jbyteArray) C.jbyteArray {
	var opts options
	if err := decode(env, input, &opts); err != nil {
		return result(env, []byte(err.Error()))
	}
	os.Setenv("HOME", opts.Dir)
	os.Setenv("TMPDIR", opts.Dir)
	b, err := start(context.Background(), opts)
	if err != nil {
		return result(env, []byte(err.Error()))
	}
	running.Store(b)
	return result(env, nil)
}

//export Java_one_jiri_easyfile_Backend_networks
func Java_one_jiri_easyfile_Backend_networks(env *C.JNIEnv, _ C.jclass, input C.jbyteArray) {
	var list []network
	if decode(env, input, &list) == nil {
		running.Load().setNetworks(list)
	}
}

//export Java_one_jiri_easyfile_Backend_storage
func Java_one_jiri_easyfile_Backend_storage(env *C.JNIEnv, _ C.jclass, input C.jbyteArray) {
	var roots []string
	if decode(env, input, &roots) == nil {
		running.Load().storage.Store(&roots)
	}
}

//export Java_one_jiri_easyfile_Backend_next
func Java_one_jiri_easyfile_Backend_next(env *C.JNIEnv, _ C.jclass) C.jbyteArray {
	b := running.Load()
	<-b.changed
	data, _ := json.Marshal(b.progress())
	return result(env, data)
}

//export Java_one_jiri_easyfile_Backend_traffic
func Java_one_jiri_easyfile_Backend_traffic(env *C.JNIEnv, _ C.jclass) C.jbyteArray {
	data, _ := json.Marshal(running.Load().traffic())
	return result(env, data)
}

//export Java_one_jiri_easyfile_Backend_media
func Java_one_jiri_easyfile_Backend_media(env *C.JNIEnv, _ C.jclass) C.jbyteArray {
	data, _ := json.Marshal(running.Load().media.next())
	return result(env, data)
}

//export Java_one_jiri_easyfile_Backend_listen
func Java_one_jiri_easyfile_Backend_listen(env *C.JNIEnv, _ C.jclass) C.jbyteArray {
	if err := running.Load().SetListen(true); err != nil {
		return result(env, []byte(err.Error()))
	}
	return result(env, nil)
}

//export Java_one_jiri_easyfile_Backend_stop
func Java_one_jiri_easyfile_Backend_stop(env *C.JNIEnv, _ C.jclass) C.jboolean {
	if running.Load().stopWork() != nil {
		return 0
	}
	return 1
}

//export Java_one_jiri_easyfile_Backend_open
func Java_one_jiri_easyfile_Backend_open(env *C.JNIEnv, _ C.jclass, input C.jbyteArray) C.jlong {
	var file struct{ FS, Path string }
	if decode(env, input, &file) != nil {
		return 0
	}
	r, err := running.Load().open(file.FS, file.Path)
	if err != nil {
		return 0
	}
	return C.jlong(cgo.NewHandle(r))
}

//export Java_one_jiri_easyfile_Backend_size
func Java_one_jiri_easyfile_Backend_size(env *C.JNIEnv, _ C.jclass, handle C.jlong) C.jlong {
	return C.jlong(cgo.Handle(handle).Value().(*reader).size)
}

//export Java_one_jiri_easyfile_Backend_read
func Java_one_jiri_easyfile_Backend_read(env *C.JNIEnv, _ C.jclass, handle C.jlong, offset C.jlong, count C.jint, dest C.jbyteArray) C.jint {
	if count < 0 || C.int(count) > C.length(env, dest) {
		return -1
	}
	data := make([]byte, min(int(count), 1<<20))
	n, err := cgo.Handle(handle).Value().(*reader).read(int64(offset), data)
	if err != nil {
		return -1
	}
	if n > 0 {
		C.put(env, dest, C.int(n), unsafe.Pointer(&data[0]))
	}
	return C.jint(n)
}

//export Java_one_jiri_easyfile_Backend_release
func Java_one_jiri_easyfile_Backend_release(env *C.JNIEnv, _ C.jclass, handle C.jlong) {
	h := cgo.Handle(handle)
	h.Value().(*reader).close()
	h.Delete()
}
