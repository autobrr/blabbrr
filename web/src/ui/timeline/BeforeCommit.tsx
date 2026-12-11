import { Component, type ReactNode } from "react"

type Props = {
  readonly watch: unknown
  readonly onBeforeChange: () => void
  readonly onChanged: () => void
  readonly children: ReactNode
}

export class BeforeCommit extends Component<Props> {
  override getSnapshotBeforeUpdate(previous: Readonly<Props>): boolean {
    if (previous.watch === this.props.watch) {
      return false
    }
    this.props.onBeforeChange()
    return true
  }

  override componentDidUpdate(_previous: Readonly<Props>, _state: unknown, changed: boolean): void {
    if (changed) {
      this.props.onChanged()
    }
  }

  override render(): ReactNode {
    return this.props.children
  }
}
