package repo

const (
	offlineCommandTypeAttachmentCreateFile = "attachment.createFile"

	offlineCommandStatusApplied           = "applied"
	offlineCommandStatusUnchanged         = "unchanged"
	offlineCommandStatusMembershipChanged = "membership_changed"

	offlineAttachmentKindOriginal         = "original"
	offlineAttachmentFieldEntityID        = "entityId"
	offlineAttachmentFieldAttachmentID    = "attachmentId"
	offlineAttachmentFieldTitle           = "title"
	offlineAttachmentFieldPrimary         = "primary"
	offlineAttachmentFieldExpected        = "expected"
	offlinePreconditionEntityExists       = "entityExists"
	offlinePreconditionAttachmentIDAbsent = "attachmentIdAbsent"
	offlinePreconditionAttachmentExists   = "attachmentExists"
	mimeTypeOctetStream                   = "application/octet-stream"
)
