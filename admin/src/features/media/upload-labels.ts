import {useMemo} from "react";
import type {MediaVersion} from "../../api";
import {useDeskLanguage, useMessages} from "../../desk-language";
import {fileSize} from "./media-api";
import {mediaMessages} from "./media-messages";
import type {UploadListLabels} from "./ui/uploader";

/** The upload list's texts in the desk language. */
export function useUploadLabels(): UploadListLabels<MediaVersion> {
  const t = useMessages(mediaMessages);
  const {locale} = useDeskLanguage();
  return useMemo(() => ({
    list: t("Uploads"),
    status: item => item.state === "queued" ? t("Waiting")
      : item.state === "uploading" ? t("Uploading {percent}%", {percent: Math.round(item.progress * 100)})
        : item.state === "done" ? t("Uploaded")
          : item.error ?? t("Upload failed"),
    progress: item => t("{name} uploaded {percent}%", {name: item.file.name, percent: Math.round(item.progress * 100)}),
    retry: t("Retry"),
    dismiss: t("Dismiss"),
    retryName: item => t("Retry {name}", {name: item.file.name}),
    dismissName: item => t("Dismiss {name}", {name: item.file.name}),
    size: bytes => fileSize(bytes, locale),
  }), [t, locale]);
}
