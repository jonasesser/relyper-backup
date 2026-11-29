// relyper: shown when the Relyper Docker guard was built from another
// version than Relyper Backup; it then refuses scripts it does not know
// (for example database sizes or SQLite-related changes of a newer release).
import React from "react";
import { Badge } from "@chakra-ui/react";

export const GuardOutdatedBadge = () => (
  <Badge
    colorPalette="orange"
    title="The Relyper Docker guard runs another version than Relyper Backup and refuses some database scripts (for example database sizes). Redeploy the docker-guard service from the same version."
    data-testid="guard-outdated"
  >
    Docker guard outdated: redeploy docker-guard
  </Badge>
);
