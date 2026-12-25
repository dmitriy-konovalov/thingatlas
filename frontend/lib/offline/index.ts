export {
  DEFAULT_FILE_SELECTION,
  OFFLINE_CONTRACT_VERSION,
  OFFLINE_SCHEMA_VERSION,
  type FinalRefusalCode,
  type OfflineAccessStatus,
  type OfflineCollectionState,
  type OfflineDisplayStatus,
  type OfflineFileDownloadOutcome,
  type OfflineFileSelection,
  type OfflineFileSyncError,
  type OfflineFileSyncOutcome,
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
  HttpOfflineFileSource,
  HttpOfflineSnapshotSource,
  type HttpOfflineSnapshotSourceOptions,
  type OfflineFileSource,
  type OfflineSnapshotSource,
  type OfflineTransportOptions,
  type SnapshotFetchOptions,
  offlineFetch,
  offlineFileRoute,
  offlineRoute,
} from "./source";

export {
  OFFLINE_DATABASE_NAME,
  OFFLINE_DATABASE_VERSION,
  OfflineStore,
  type OfflineCollectionRead,
  type OfflineFileCommitInput,
  type OfflineFileInput,
  type OfflineStoreOptions,
  type OfflineUpdateBase,
  type OfflineUpdateToken,
  type StoredOfflineCopy,
  type StoredOfflineFile,
  type StoredOfflineFileSummary,
} from "./store";

export {
  OfflineSyncClient,
  createOfflineSyncClient,
  type OfflineDocumentTarget,
  type OfflineEventTarget,
  type OfflineLifecycleEnvironment,
  type OfflineSyncClientOptions,
} from "./client";

export {
  classifyFileResponse,
  findSnapshotAttachment,
  isAbortError,
  isBlobBackedAttachment,
  isQuotaExceededError,
  listOfflineAttachmentTypes,
  requiredOfflineFileIds,
  requiredOfflineFiles,
  type FileResponseOptions,
  type OfflineAttachmentTypeSummary,
} from "./files";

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
  checkOfflineColdStartReadiness,
  type OfflineColdStartCache,
  type OfflineColdStartCacheStorage,
  type OfflineColdStartEnvironment,
  type OfflineColdStartReadiness,
  type OfflineColdStartServiceWorkerContainer,
  type OfflineColdStartServiceWorkerRegistration,
  type OfflineColdStartState,
} from "./cold-start";

export {
  isBlockedApiWrite,
  isBrowserOffline,
  isOfflineWriteBlocked,
  isWriteDialogId,
  isWriteOrAdminRoute,
  readOnlyRedirectPath,
} from "./guard";

export {
  EMPTY_QUEUE_COUNTS,
  OFFLINE_OPERATION_VERSION,
  OFFLINE_WRITE_CONTRACT_VERSION,
  buildResolvedWireEnvelope,
  canonicalJsonString,
  canonicalizeJson,
  countOperationStatuses,
  defaultPreconditionsForCommand,
  isAcceptedResult,
  isWritePreparedSnapshot,
  operationMatchesWriteBasis,
  queueStatusForResult,
  readWriteBasis,
  resolveCommandIntentBindings,
  resultCoversOperation,
  validateCommandResult,
  validateResolvedWire,
  type AcquireOfflineLeaseResult,
  type ClaimOfflineOperationResult,
  type DiscardOfflineOperationResult,
  type FreezeOfflineWireOptions,
  type FreezeOfflineWireResult,
  type OfflineBindResolution,
  type OfflineClaimFailure,
  type OfflineCommandEnvelope,
  type OfflineCommandResult,
  type OfflineCommandResultStatus,
  type OfflineConflictEntry,
  type OfflineFreezeWireFailure,
  type OfflineLocalEffect,
  type OfflineLocalView,
  type OfflineNewOperation,
  type OfflineOperationError,
  type OfflineOutgoingFileInput,
  type OfflineQueueCounts,
  type OfflineQueueStatus,
  type OfflineQueueSummary,
  type OfflineQueuedOperation,
  type OfflineRecordOutcomeFailure,
  type OfflineRemovedRecords,
  type OfflineResultRecords,
  type OfflineWriteBasis,
  type OfflineWriteFailure,
  type OfflineWriteGuard,
  type OfflineWriteMaintenanceEntry,
  type OfflineWriteSnapshot,
  type OfflineWriteTemplate,
  type PauseOfflineOperationResult,
  type RecordOfflineOutcomeResult,
  type ReleaseOfflineLeaseResult,
  type SaveOfflineOperationResult,
  type StoredOfflineConfirmedResult,
  type StoredOfflineLease,
  type StoredOfflineOperation,
  type StoredOfflineOutgoingFile,
  type StoredOfflineOverlay,
} from "./write-queue";

export { applyCommandResult, applyLocalEffect, buildLocalSnapshot, queueNeededFileIds } from "./overlay";
