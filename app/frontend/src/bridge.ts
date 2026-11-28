import { Events } from "@wailsio/runtime";
import type { State } from "./types";

export type Cmd =
  | "hello" | "connect" | "confirmSwitch" | "cancelSwitch" | "ignoreOtherVpn" | "recheck"
  | "chooseExit" | "noExit" | "changeExit" | "skipExit" | "toggle" | "forget" | "uninstall" | "dismiss" | "openPrivacy" | "openSite"
  | "setAutostart" | "setAutoConnect"
  | "loginStart" | "loginCancel" | "loginEmail" | "loginCode" | "loginResend" | "loginChangeEmail"
  | "signOut" | "deleteAccount" | "openAccountDelete" | "openSupport"
  | "openHelp" | "closeHelp" | "sendHelp" | "copyDiagnostics";

export function send(cmd: Cmd, arg = ""): void {
  void Events.Emit("jetbox:cmd", { cmd, arg });
}

export function onState(cb: (s: State) => void): () => void {
  return Events.On("jetbox:state", (ev: { data: State }) => cb(ev.data));
}
