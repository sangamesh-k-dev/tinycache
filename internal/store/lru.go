package store

func (s *Store) touchLocked(key string) {
	if elem, ok := s.lruIndex[key]; ok {
		s.lru.MoveToFront(elem)
		return
	}
	elem := s.lru.PushFront(key)
	s.lruIndex[key] = elem
}

func (s *Store) removeEntryLocked(key string, entry *Entry) {
	delete(s.items, key)
	if elem, ok := s.lruIndex[key]; ok {
		s.lru.Remove(elem)
		delete(s.lruIndex, key)
	}
	s.usedBytes -= entry.Size
	if s.usedBytes < 0 {
		s.usedBytes = 0
	}
}

func (s *Store) evictIfNeededLocked(protectedKey string) {
	evicted := int64(0)
	for s.usedBytes > s.maxBytes && s.lru.Len() > 0 {
		victimElem := s.lru.Back()
		if victimElem == nil {
			break
		}
		victimKey := victimElem.Value.(string)
		if victimKey == protectedKey {
			prev := victimElem.Prev()
			if prev == nil {
				break
			}
			victimElem = prev
			victimKey = victimElem.Value.(string)
		}

		victimEntry, ok := s.items[victimKey]
		if !ok {
			s.lru.Remove(victimElem)
			delete(s.lruIndex, victimKey)
			continue
		}

		s.removeEntryLocked(victimKey, victimEntry)
		evicted++
	}
	if evicted > 0 && s.metrics != nil {
		s.metrics.AddEvictedKeys(evicted)
	}
}
