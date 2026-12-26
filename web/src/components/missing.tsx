import { DocumentTitle } from "@luminyra/console/console";
import { Heading } from "@luminyra/console/records";
import { buttonVariants } from "@luminyra/console/ui/button";
import { Empty, EmptyContent, EmptyDescription, EmptyHeader } from "@luminyra/console/ui/empty";
import { cloneElement, type ReactElement } from "react";

// Missing stands in for the page of something that is not there: what is not,
// why, and link, which leads to where the others are.
export function Missing({ title, children, link, to }: { title: string; children: string; link: ReactElement<{ className?: string }>; to: string }) {
  return (
    <Empty className="mt-16">
      <DocumentTitle>{title}</DocumentTitle>
      <EmptyHeader className="max-w-md">
        <Heading className="text-section break-words">{title}</Heading>
        <EmptyDescription className="break-words">{children}</EmptyDescription>
      </EmptyHeader>
      <EmptyContent>
        {cloneElement(link, { className: buttonVariants() }, to)}
      </EmptyContent>
    </Empty>
  );
}
