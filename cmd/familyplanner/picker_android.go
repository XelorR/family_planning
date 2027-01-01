//go:build android

package main

/*
#include <jni.h>
#include <stdlib.h>
#include <string.h>
#include <stdint.h>

// Вызывает static String app.familyplanner.Storage.call(Context, String, String).
// Класс грузится через ClassLoader приложения: FindClass из потока Go его не видит.
static char* fp_call(uintptr_t vm_, uintptr_t ctx_, const char* method, const char* args) {
	JavaVM* vm = (JavaVM*)vm_;
	JNIEnv* env = NULL;
	int attached = 0;
	char* out = NULL;
	jobject loader = NULL; jclass ctxCls = NULL, clCls = NULL, cls = NULL;
	jstring name = NULL, jm = NULL, ja = NULL, r = NULL;

	jint st = (*vm)->GetEnv(vm, (void**)&env, JNI_VERSION_1_6);
	if (st == JNI_EDETACHED) {
		// (void*): в jni.h JDK и NDK у этого аргумента разные типы
		if ((*vm)->AttachCurrentThread(vm, (void*)&env, NULL) != JNI_OK) return NULL;
		attached = 1;
	} else if (st != JNI_OK) {
		return NULL;
	}
	jobject ctx = (jobject)ctx_;
	ctxCls = (*env)->GetObjectClass(env, ctx);
	jmethodID getCL = (*env)->GetMethodID(env, ctxCls, "getClassLoader", "()Ljava/lang/ClassLoader;");
	loader = (*env)->CallObjectMethod(env, ctx, getCL);
	clCls = (*env)->FindClass(env, "java/lang/ClassLoader");
	jmethodID loadClass = (*env)->GetMethodID(env, clCls, "loadClass", "(Ljava/lang/String;)Ljava/lang/Class;");
	name = (*env)->NewStringUTF(env, "app.familyplanner.Storage");
	cls = (jclass)(*env)->CallObjectMethod(env, loader, loadClass, name);
	if ((*env)->ExceptionCheck(env) || cls == NULL) { (*env)->ExceptionClear(env); goto done; }
	jmethodID call = (*env)->GetStaticMethodID(env, cls, "call", "(Landroid/content/Context;Ljava/lang/String;Ljava/lang/String;)Ljava/lang/String;");
	if ((*env)->ExceptionCheck(env) || call == NULL) { (*env)->ExceptionClear(env); goto done; }
	jm = (*env)->NewStringUTF(env, method);
	ja = (*env)->NewStringUTF(env, args);
	r = (jstring)(*env)->CallStaticObjectMethod(env, cls, call, ctx, jm, ja);
	if ((*env)->ExceptionCheck(env)) { (*env)->ExceptionClear(env); goto done; }
	if (r != NULL) {
		const char* s = (*env)->GetStringUTFChars(env, r, NULL);
		if (s != NULL) { out = strdup(s); (*env)->ReleaseStringUTFChars(env, r, s); }
	}
done:
	if (r) (*env)->DeleteLocalRef(env, r);
	if (ja) (*env)->DeleteLocalRef(env, ja);
	if (jm) (*env)->DeleteLocalRef(env, jm);
	if (cls) (*env)->DeleteLocalRef(env, cls);
	if (name) (*env)->DeleteLocalRef(env, name);
	if (clCls) (*env)->DeleteLocalRef(env, clCls);
	if (loader) (*env)->DeleteLocalRef(env, loader);
	if (ctxCls) (*env)->DeleteLocalRef(env, ctxCls);
	if (attached) (*vm)->DetachCurrentThread(vm);
	return out;
}
*/
import "C"

import (
	"encoding/json"
	"errors"
	"runtime"
	"time"
	"unsafe"

	"gioui.org/app"

	"familyplanner/internal/jsonascii"
)

func pickerAvailable() bool { return true }

func folderHint() string { return T("/storage/emulated/0/Sync/Family") }

// javaCall передаёт и получает JSON только из ASCII (\uXXXX): JNI работает с «modified UTF-8».
func javaCall(method string, arg any) (json.RawMessage, error) {
	runtime.LockOSThread() // Attach/Detach в пределах одного потока ОС
	defer runtime.UnlockOSThread()
	cm, ca := C.CString(method), C.CString(jsonascii.Marshal(arg))
	defer C.free(unsafe.Pointer(cm))
	defer C.free(unsafe.Pointer(ca))
	r := C.fp_call(C.uintptr_t(app.JavaVM()), C.uintptr_t(app.AppContext()), cm, ca)
	if r == nil {
		return nil, errors.New(T("Android API call failed"))
	}
	defer C.free(unsafe.Pointer(r))
	return json.RawMessage(C.GoString(r)), nil
}

type pickState struct {
	State   string `json:"state"` // pending | done | cancel | error
	Path    string `json:"path"`
	Message string `json:"message"`
}

// pickFolder: при необходимости просит «Доступ ко всем файлам», затем открывает
// системный выбор папки и переводит её в обычный путь, который видит и Syncthing.
func pickFolder() (string, error) {
	if _, err := javaCall("pick", nil); err != nil {
		return "", err
	}
	for {
		time.Sleep(200 * time.Millisecond)
		raw, err := javaCall("pollPick", nil)
		if err != nil {
			return "", err
		}
		var st pickState
		if err := json.Unmarshal(raw, &st); err != nil {
			return "", err
		}
		switch st.State {
		case "pending":
			continue
		case "done":
			return st.Path, nil
		case "cancel":
			return "", nil
		default:
			return "", errors.New(T(st.Message))
		}
	}
}
