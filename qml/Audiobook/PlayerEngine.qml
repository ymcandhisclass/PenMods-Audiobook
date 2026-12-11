import QtQuick 2.12
import QtMultimedia 5.15

// 真实音频引擎（唯一 import QtMultimedia 的文件）
// 由 Player.qml 动态创建：PyQt5 离屏/无多媒体插件的环境里创建失败，
// 失败被 Player 捕获并静默降级，不影响页面渲染。
Item {
    id: engine

    visible: false
    width: 0
    height: 0

    property string source: ""
    property bool playing: false
    property real position: 0
    property real duration: 0
    property real volume: 0.9
    property var audioOutput: null
    property string lastError: ""

    signal finished()
    signal failed(string message)

    MediaPlayer {
        id: mp
        volume: engine.volume

        onPositionChanged: engine.position = position
        onDurationChanged: engine.duration = duration
        onPlaybackStateChanged: engine.playing = (playbackState === MediaPlayer.PlayingState)
        onSourceChanged: engine.lastError = ""
        onStatusChanged: {
            if (status === MediaPlayer.EndOfMedia) {
                engine.finished()
            } else if (status === MediaPlayer.InvalidMedia) {
                engine.lastError = "" + errorString
                engine.failed(engine.lastError)
            }
        }
        onError: {
            engine.lastError = "" + errorString
            engine.failed(engine.lastError)
        }
    }

    Component.onCompleted: {
        // Qt5.15 的 MediaPlayer 自带音频输出；若运行时有 AudioOutput 类型
        //（Qt6 风格）就额外挂一个，拿不到就保持 Qt5 内建输出。
        try {
            var ao = Qt.createQmlObject('import QtMultimedia 5.15; AudioOutput { volume: 0.9 }', engine)
            audioOutput = ao
            try {
                if (typeof mp.audioOutput !== "undefined") mp.audioOutput = ao
            } catch (e0) {}
        } catch (e) {
            audioOutput = null
        }
    }

    function setSource(url) {
        source = url
        mp.source = url
    }

    function play() { mp.play() }
    function pause() { mp.pause() }
    function stop() { mp.stop() }
    function seek(ms) { mp.seek(Math.max(0, ms)) }
}
