package me.xarvel.haptipad.nativemodule

// The controller's touch surface. React Native's touch events carry no touch size, and a harder
// press on a stick (its click, L3/R3) is read from the size: a thumb pressed harder flattens and
// covers more glass (MotionEvent.getTouchMajor). Every touch gets its own id for its whole life
// (Android reuses pointer ids at once); positions and sizes are in dp, like React Native's.

import android.annotation.SuppressLint
import android.content.Context
import android.view.MotionEvent
import expo.modules.kotlin.AppContext
import expo.modules.kotlin.viewevent.EventDispatcher
import expo.modules.kotlin.views.ExpoView

class HaptipadTouchView(context: Context, appContext: AppContext) : ExpoView(context, appContext) {
  private val onTouches by EventDispatcher()
  private val ids = HashMap<Int, Int>()  // pointer id -> touch id
  private var nextId = 1

  @SuppressLint("ClickableViewAccessibility")
  override fun onTouchEvent(event: MotionEvent): Boolean {
    val density = resources.displayMetrics.density
    when (event.actionMasked) {
      MotionEvent.ACTION_DOWN, MotionEvent.ACTION_POINTER_DOWN -> {
        val i = event.actionIndex
        val id = nextId
        nextId = if (nextId >= 1_000_000_000) 1 else nextId + 1
        ids[event.getPointerId(i)] = id
        send("start", listOf(touch(event, i, id, density)))
      }
      MotionEvent.ACTION_MOVE -> {
        val list = ArrayList<Map<String, Any>>(event.pointerCount)
        for (i in 0 until event.pointerCount) {
          val id = ids[event.getPointerId(i)] ?: continue
          list.add(touch(event, i, id, density))
        }
        send("move", list)
      }
      MotionEvent.ACTION_UP, MotionEvent.ACTION_POINTER_UP -> {
        val i = event.actionIndex
        val id = ids.remove(event.getPointerId(i))
        // Android 13 and later mark a touch they decided was a palm with FLAG_CANCELED
        val phase = if ((event.flags and MotionEvent.FLAG_CANCELED) != 0) "cancel" else "end"
        if (id != null) send(phase, listOf(touch(event, i, id, density)))
      }
      MotionEvent.ACTION_CANCEL -> {
        val list = ArrayList<Map<String, Any>>()
        for (i in 0 until event.pointerCount) {
          val id = ids.remove(event.getPointerId(i)) ?: continue
          list.add(touch(event, i, id, density))
        }
        ids.clear()
        send("cancel", list)
      }
    }
    return true
  }

  private fun touch(e: MotionEvent, i: Int, id: Int, density: Float): Map<String, Any> = mapOf(
    "id" to id,
    "x" to (e.getX(i) / density).toDouble(),
    "y" to (e.getY(i) / density).toDouble(),
    "size" to (e.getTouchMajor(i) / 2f / density).toDouble(),
  )

  private fun send(phase: String, touches: List<Map<String, Any>>) {
    if (touches.isEmpty()) return
    onTouches(mapOf("phase" to phase, "touches" to touches))
  }
}
