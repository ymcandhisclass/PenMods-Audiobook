import QtQuick 2.12
Item {
    width: 200; height: 100
    Loader { id: l; anchors.fill: parent }
    Component.onCompleted: {
        try {
            l.setSource("Child.qml", { params: { x: 42 } })
            console.log("SETSOURCE_OK")
        } catch (e) {
            console.log("SETSOURCE_ERR " + e)
        }
    }
}
