export {
  DEFAULT_FILE_SELECTION,
  OFFLINE_CONTRACT_VERSION,
  OFFLINE_SCHEMA_VERSION,
  type FinalRefusalCode,
  type OfflineAccessStatus,
  type OfflineCollectionState,
  type OfflineDisplayStatus,
  type OfflineFileSelection,
  type OfflineScope,
  type OfflineSnapshotAttachment,
  type OfflineSnapshotCollection,
  type OfflineSnapshotEntity,
  type OfflineSnapshotEntityType,
  type OfflineSnapshotField,
  type OfflineSnapshotTag,
  type OfflineSnapshotV1,
  type OfflineVisibility,
  type SnapshotCheckOutcome,
  type SnapshotOutcome,
  type TemporaryRefusalCode,
} from "./types";

export { OfflineSnapshotValidationError, validateSnapshot } from "./snapshot-validation";

export { classifySnapshotResponse } from "./outcome";

export {
  HttpOfflineSnapshotSource,
  type HttpOfflineSnapshotSourceOptions,
  type OfflineSnapshotSource,
  type OfflineTransportOptions,
  type SnapshotFetchOptions,
  offlineFetch,
  offlineRoute,
} from "./source";

export {
  OFFLINE_DATABASE_NAME,
  OFFLINE_DATABASE_VERSION,
  OfflineStore,
  type OfflineCollectionRead,
  type OfflineFileInput,
  type OfflineStoreOptions,
  type OfflineUpdateBase,
  type OfflineUpdateToken,
  type StoredOfflineCopy,
  type StoredOfflineFile,
} from "./store";

export {
  OfflineSyncClient,
  createOfflineSyncClient,
  type OfflineDocumentTarget,
  type OfflineEventTarget,
  type OfflineLifecycleEnvironment,
  type OfflineSyncClientOptions,
} from "./client";

export { findSnapshotAttachment, requiredOfflineFileIds } from "./files";

export {
  buildOfflineTree,
  buildOfflineQueryPlan,
  createOfflineSearchIndex,
  foldSearchText,
  OfflineQueryError,
  OfflineSearchIndex,
  parseAssetIdString,
  queryOfflineEntities,
  snapshotAssetIdNumber,
  tokenizeSearchQuery,
  type OfflineFieldFilter,
  type OfflineItemQuery,
  type OfflineQueryPlan,
  type OfflineQueryResult,
  type OfflineTreeItem,
} from "./search";

export { OfflineCollectionReader, createOfflineCollectionReader, type OfflineStats } from "./collection-reader";

export {
  buildAssetListPath,
  buildLabelTargetPath,
  entityKindFromSnapshot,
  parseQrValue,
  resolveLabelInSnapshot,
  withCollectionQuery,
  type LabelEntityKind,
  type LabelTarget,
  type ParseQrOptions,
  type ParsedAssetLabel,
  type ParsedEntityLabel,
  type ParsedQrLabel,
  type ParsedRouteLabel,
  type SnapshotLabelResolution,
} from "./labels";

export {
  downloadBackupKitCsv,
  downloadBackupKitZip,
  filenameFromContentDisposition,
  loadBackupKitOriginals,
  type BackupKitFailure,
  type BackupKitOptions,
  type BackupKitOriginalsOptions,
  type BackupKitOriginalsOutcome,
  type BackupKitOriginal,
  type BackupKitOutcome,
} from "./backup-kit";

export {
  clearCachedUser,
  offlineInstanceId,
  readActiveOfflinePrincipal,
  readCachedUser,
  storeCachedUser,
  syntheticCachedUser,
} from "./session-cache";

export {
  isBlockedApiWrite,
  isBrowserOffline,
  isOfflineWriteBlocked,
  isWriteDialogId,
  isWriteOrAdminRoute,
  readOnlyRedirectPath,
} from "./guard";
