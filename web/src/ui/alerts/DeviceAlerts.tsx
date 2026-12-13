import { useEffect } from "react"

import { checkingDevice, deviceAlert } from "@/core/presentation"
import type { Standing } from "@/core/alerts"

import { useAlerts, useAlertsState } from "../kit"
import { Button } from "../primitives"

const explanations: Record<Standing["kind"], string> = {
  checking: checkingDevice,
  unsupported: "",
  blocked: "Notifications are blocked for blabbrr in this browser. Allow them in the site settings, then come back here.",
  off: deviceAlert(false, false).hint,
  on: deviceAlert(true, false).hint,
}

const reasons = {
  insecure: "Notifications need blabbrr to be served over HTTPS.",
  install: "On an iPhone or iPad, add blabbrr to the Home Screen first. Then open it from there and turn notifications on.",
  browser: "This browser cannot show notifications for blabbrr.",
} as const

export function DeviceAlerts() {
  const alerts = useAlerts()
  const { standing, busy, problem } = useAlertsState()

  useEffect(() => {
    void alerts.refresh()
  }, [alerts])

  return (
    <div className="alerts" data-standing={standing.kind} aria-busy={busy || standing.kind === "checking"}>
      <p>{standing.kind === "unsupported" ? reasons[standing.why] : explanations[standing.kind]}</p>
      {(standing.kind === "off" || standing.kind === "on") && <p className="alerts-note">The text is encrypted for this device, so the push service cannot read it.</p>}
      <p className="form-error" role="alert" data-shown={problem === null ? undefined : ""}>
        {problem}
      </p>
      {standing.kind === "off" && (
        <Button type="button" disabled={busy} onClick={() => void alerts.turnOn()}>
          {deviceAlert(false, busy).action}
        </Button>
      )}
      {standing.kind === "on" && (
        <Button type="button" variant="outline" disabled={busy} onClick={() => void alerts.turnOff()}>
          {deviceAlert(true, busy).action}
        </Button>
      )}
    </div>
  )
}

export function useDeviceStatus(): Standing["kind"] {
  const alerts = useAlerts()
  const { standing } = useAlertsState()
  useEffect(() => {
    void alerts.refresh()
  }, [alerts])
  return standing.kind
}
