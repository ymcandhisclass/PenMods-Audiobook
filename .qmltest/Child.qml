import QtQuick 2.12
Item {
    property var params: ({})
    Component.onCompleted: console.log("CHILD_COMPLETED params=" + JSON.stringify(params))
}
