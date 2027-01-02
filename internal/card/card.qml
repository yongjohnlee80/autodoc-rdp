// The card's form: the connections at the left, the chosen one's details at the right, and the buttons under both.
// Each question, and each wait, is a dialog over it. The picture of the desktop is not here: it is pixels
// (internal/screen).
import tui 1.0
import autodoc.plugin 1.0
import rdp 1.0

Window {
    palette.window: Theme.app.base; palette.windowText: Theme.app.text // as a card's own ground
    palette.base: Theme.app.base; palette.text: Theme.app.text
    palette.button: Theme.app.button; palette.buttonText: Theme.app.buttonText
    palette.highlight: Theme.app.highlight; palette.highlightedText: Theme.app.highlightedText
    palette.accent: Theme.menu.accent

    Shortcut { sequence: "c"; onActivated: App.connect() }
    Shortcut { sequence: "n"; onActivated: App.create() }
    Shortcut { sequence: "e"; onActivated: App.edit() }
    Shortcut { sequence: "r"; onActivated: App.remove() }
    Shortcut { sequence: "q"; onActivated: App.hide() }

    Flex {
        direction: Tui.Vertical
        Text { text: App.problem; visible: App.hasProblem; wrapMode: Tui.WordWrap; font.bold: true }
        Flex {
            direction: Tui.Horizontal
            Layout.fillHeight: true
            ListView {
                id: connections
                focus: true
                model: App.connections
                textRole: "label"
                currentIndex: App.chosen
                Layout.preferredWidth: 28
                onCurrentIndexChanged: App.choose(index)
                onActivated: App.connect()
            }
            Text { text: " "; Layout.preferredWidth: 2 }
            Text { text: App.details; wrapMode: Tui.WordWrap; Layout.fillWidth: true }
        }
        Flex {
            direction: Tui.Horizontal
            Text { text: " "; Layout.fillWidth: true }
            Flow {
                spacing: 2
                Button { text: "&Connect"; visible: App.some; onClicked: App.connect() }
                Button { text: "&New…"; onClicked: App.create() }
                Button { text: "&Edit…"; visible: App.some; onClicked: App.edit() }
                Button { text: "&Remove…"; visible: App.some; onClicked: App.remove() }
            }
            Text { text: " "; Layout.fillWidth: true }
        }
    }

    Dialog {
        id: form
        palette.window: Theme.app.window; palette.windowText: Theme.app.windowText
        title: App.formTitle
        helpText: App.formError
        width: 64; maxWidthPercent: 95; maxHeightPercent: 95
        dim: false
        closeOnQ: true
        onAccepted: App.save(formName.text, formAddress.text, formUser.text, formCommand.text)
        onRejected: App.leaveForm()
        Flex {
            direction: Tui.Vertical
            Text { text: "Name" }
            TextField { id: formName; text: App.formName; onAccepted: App.saveByEnter(formName.text, formAddress.text, formUser.text, formCommand.text) }
            Text { text: "Address" }
            TextField { id: formAddress; text: App.formAddress; onAccepted: App.saveByEnter(formName.text, formAddress.text, formUser.text, formCommand.text) }
            Text { text: "User" }
            TextField { id: formUser; text: App.formUser; onAccepted: App.saveByEnter(formName.text, formAddress.text, formUser.text, formCommand.text) }
            Text { text: "A command that prints the password, as “pass show rdp/office” does. Without one you are asked each time."; wrapMode: Tui.WordWrap }
            TextField { id: formCommand; text: App.formCommand; onAccepted: App.saveByEnter(formName.text, formAddress.text, formUser.text, formCommand.text) }
        }
        DialogButtonBox {
            Button { text: "&Save"; DialogButtonBox.buttonRole: DialogButtonBox.AcceptRole }
            Button { text: "&Cancel"; DialogButtonBox.buttonRole: DialogButtonBox.RejectRole }
        }
    }

    // No comes first and has the keys, so that Enter alone agrees to nothing.
    Dialog {
        id: question
        palette.window: Theme.app.window; palette.windowText: Theme.app.windowText
        title: App.askTitle
        width: 64; maxWidthPercent: 95; maxHeightPercent: 95
        dim: false
        closeOnQ: true
        onAccepted: App.yes()
        onRejected: App.no()
        Text { text: App.askText; wrapMode: Tui.WordWrap }
        DialogButtonBox {
            Button { text: App.askNo; DialogButtonBox.buttonRole: DialogButtonBox.RejectRole }
            Button { text: App.askYes; DialogButtonBox.buttonRole: DialogButtonBox.AcceptRole }
        }
    }

    Dialog {
        id: password
        palette.window: Theme.app.window; palette.windowText: Theme.app.windowText
        title: App.passwordTitle
        helpText: App.passwordError
        width: 64; maxWidthPercent: 95; maxHeightPercent: 95
        dim: false
        onAccepted: App.signIn(secret.text)
        onRejected: App.cancel()
        Flex {
            direction: Tui.Vertical
            Text { text: App.passwordFor; wrapMode: Tui.WordWrap }
            TextField { id: secret; echoMode: TextInput.Password; onAccepted: App.signInByEnter(secret.text) }
        }
        DialogButtonBox {
            Button { text: "C&onnect"; DialogButtonBox.buttonRole: DialogButtonBox.AcceptRole }
            Button { text: "&Cancel"; DialogButtonBox.buttonRole: DialogButtonBox.RejectRole }
        }
    }

    Dialog {
        id: busy
        palette.window: Theme.app.window; palette.windowText: Theme.app.windowText
        title: App.busyTitle
        width: 64; maxWidthPercent: 95; maxHeightPercent: 95
        dim: false
        closeOnQ: true
        onRejected: App.cancel()
        Text { text: App.busyText; wrapMode: Tui.WordWrap }
        DialogButtonBox {
            Button { text: "&Cancel"; DialogButtonBox.buttonRole: DialogButtonBox.RejectRole }
        }
    }
}
