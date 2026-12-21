import QtQuick
import Quickshell
import qs.Commons
import qs.Ui

// reroute's icon in Omarchy's bar, put there by reroute (Settings → Bar icon).
// A click drops down its panel under the bar, where the click was; a right
// click opens its window. reroute is started if it isn't running.
BarWidget {
  id: root
  moduleName: "usereroute.reroute"

  // written in by reroute when it puts the widget here
  readonly property string reroute: "__REROUTE__"

  implicitWidth: button.implicitWidth
  implicitHeight: button.implicitHeight

  BarIconButton {
    id: button
    anchors.fill: parent
    bar: root.bar
    text: String.fromCodePoint(0xf15c6) // nf-md-bird
    tooltipText: "reroute"
    onPressed: function(b) {
      Quickshell.execDetached(b === Qt.RightButton ? [root.reroute, "app"] : [root.reroute, "panel"])
    }
  }
}
