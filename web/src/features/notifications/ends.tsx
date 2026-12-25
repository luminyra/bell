import { ChannelIcon, DeliveryState, NotificationState, useChannelName } from "@/components/labels";
import type { NotificationView } from "@/lib/api";

// Ends is how a notification went: how each of its deliveries ended, or how far
// it is without one.
export function Ends({ of: { notification: n } }: { of: NotificationView }) {
  const channelName = useChannelName();
  if (!n.deliveries?.length) {
    return (
      <span className="inline-flex">
        <NotificationState state={n.state} />
      </span>
    );
  }
  return (
    <ul className="flex flex-wrap gap-x-4 gap-y-1.5">
      {n.deliveries.map((d) => (
        <li key={d.id} className="inline-flex items-center gap-1.5" title={channelName(d.channel)}>
          <ChannelIcon channel={d.channel} />
          <span className="sr-only">{channelName(d.channel)}</span>
          <DeliveryState state={d.state} />
        </li>
      ))}
    </ul>
  );
}
