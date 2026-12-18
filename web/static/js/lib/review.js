// The review of new repositories: until a CardOut admin approves one, the server reads nothing of
// it and takes no new, queued or picked card in it.
import { t } from "./i18n.js";

// Whether repo waits for that approval or was refused it.
export const isClosed = (repo) =>
  repo?.review === "pending" || repo?.review === "rejected";

// The name of a control that a closed repository turns off, saying why.
export const closedLabel = (label) => t("review.off", { label });

// A repository's name in a picker, with its state while it is closed.
export const reviewOption = (repo) =>
  isClosed(repo)
    ? t("review.option", {
        name: repo.name,
        state: t(`review.${repo.review}`),
      })
    : repo.name;
