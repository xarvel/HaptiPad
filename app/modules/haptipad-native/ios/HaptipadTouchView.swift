// The controller's touch surface. React Native's touch events carry no touch size, and a harder
// press on a stick (its click, L3/R3) is read from the size: iPhones since the 11 have no force
// sensor, but a thumb pressed harder flattens and covers more glass (UITouch.majorRadius).
// Every touch gets its own id for its whole life; positions are in points from the view's corner,
// which is the screen's corner: the view fills the app.
import ExpoModulesCore
import UIKit

final class HaptipadTouchView: ExpoView {
  let onTouches = EventDispatcher()
  private var ids: [ObjectIdentifier: Int] = [:]
  private var nextId = 1

  required init(appContext: AppContext? = nil) {
    super.init(appContext: appContext)
    isMultipleTouchEnabled = true
    isExclusiveTouch = false
    backgroundColor = .clear
  }

  override func touchesBegan(_ touches: Set<UITouch>, with event: UIEvent?) {
    send(touches, phase: "start")
  }

  override func touchesMoved(_ touches: Set<UITouch>, with event: UIEvent?) {
    send(touches, phase: "move")
  }

  override func touchesEnded(_ touches: Set<UITouch>, with event: UIEvent?) {
    send(touches, phase: "end")
  }

  override func touchesCancelled(_ touches: Set<UITouch>, with event: UIEvent?) {
    send(touches, phase: "cancel")
  }

  private func send(_ touches: Set<UITouch>, phase: String) {
    var list: [[String: Any]] = []
    for touch in touches {
      let key = ObjectIdentifier(touch)
      let id: Int
      if phase == "start" {
        id = nextId
        nextId = nextId >= 1_000_000_000 ? 1 : nextId + 1
        ids[key] = id
      } else if let known = ids[key] {
        id = known
        if phase != "move" { ids[key] = nil }
      } else {
        continue
      }
      let p = touch.location(in: self)
      list.append(["id": id, "x": Double(p.x), "y": Double(p.y), "size": Double(touch.majorRadius)])
    }
    if !list.isEmpty {
      onTouches(["phase": phase, "touches": list])
    }
  }
}
