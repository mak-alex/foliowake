package main

import "libreshelf/book"

const epubAnchorEquivalence = "epub-creator-order-v1"

type anchorEquivalence struct {
	Kind              string `json:"kind"`
	UploadedContentID string `json:"uploaded_content_id"`
	RetainedContentID string `json:"retained_content_id"`
}

func (b localBook) localAnchor(position book.Position) book.Position {
	if pair := b.AnchorEquivalence; pair != nil && position.ContentID == pair.RetainedContentID {
		position.ContentID = pair.UploadedContentID
	}
	return position
}

func (b localBook) serverAnchor(position book.Position) book.Position {
	if pair := b.AnchorEquivalence; pair != nil && position.ContentID == pair.UploadedContentID {
		position.ContentID = pair.RetainedContentID
	}
	return position
}

func (b localBook) localState(state recordState) recordState {
	state.Position = b.localAnchor(state.Position)
	return state
}

func (l *localLibrary) equivalentCopy(remoteID string) (localBook, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, b := range l.books {
		if b.AnchorEquivalence != nil && b.RemoteID == remoteID && b.ImportTarget == l.profileKey && l.localPath(b) != "" {
			return b, true
		}
	}
	return localBook{}, false
}

func (l *localLibrary) hasEquivalentBooks() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, b := range l.books {
		if b.AnchorEquivalence != nil && b.ImportTarget == l.profileKey {
			return true
		}
	}
	return false
}
