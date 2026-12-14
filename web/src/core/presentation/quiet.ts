export const quietTitle = "Do Not Disturb"
export const temporaryMuteTitle = "Mute conversation"

const durations = [
  { minutes: 15, label: "15 minutes" },
  { minutes: 60, label: "1 hour" },
  { minutes: 480, label: "8 hours" },
  { minutes: 1440, label: "24 hours" },
]

export function quietPanel(room: string | null, until: number | undefined) {
  if (room !== null) {
    return { title: temporaryMuteTitle, hint: `Pause alerts for ${room} on all devices.`, choices: durations }
  }
  const clock = (timestamp: number) => {
    const end = new Date(timestamp)
    return [end.getHours(), end.getMinutes()].map((value) => String(value).padStart(2, "0")).join(":")
  }
  const hint = !until ? "Pause alerts on all devices. Messages and unread counts will still update."
    : until < 0 ? "Alerts are paused on all devices." : `Alerts are paused on all devices until ${clock(until)}.`
  return {
    title: quietTitle, hint,
    choices: [
      ...(until ? [{ minutes: 0, label: "Resume alerts" }] : []),
      ...durations,
      ...(until === -1 ? [] : [{ minutes: -1, label: "Until I turn it off" }]),
    ],
  }
}
