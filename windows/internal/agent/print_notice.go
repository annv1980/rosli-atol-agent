package agent

import (
	"maps"
	"os"
	"path/filepath"
	"strings"
)

func (r Reply) isPrintNotice() bool {
	return r.Data["service_original_printed"] == true
}

func (r Reply) printNotice() Reply {
	if r.Data == nil || r.Data["uuid"] != r.ID {
		return unknown(r.ID)
	}
	r.Data = maps.Clone(r.Data)
	r.Data["service_original_printed"] = true
	return r
}

// The installer may recognize this delivery only beside its own confirmed
// end marker, the matching answer and an acknowledged delivery.
func (r Reply) originalPrintDigest(path string) string {
	end, err := readRecord(path + ".paper.end")
	if err != nil || !key.Match(end) || r.Data == nil || r.Data["uuid"] != r.ID || string(end) != fingerprint(r.printNotice()) {
		return ""
	}
	marker, err := readRecord(path + ".paper")
	if err != nil || !key.Match(marker) {
		return ""
	}
	return string(end)
}

func (j Journal) pendingPrint(a Access, id string) (Reply, bool) {
	path := filepath.Join(j.Dir, id)
	i, ok := readIntent(path, a.Public+"/"+a.Serial+"/"+a.Device, id)
	if !ok {
		return Reply{}, false
	}
	answer := readAnswer(path+".answer", i.Binding, id, i.Digest)
	if answer.originalPrintDigest(path) == "" {
		return Reply{}, false
	}
	r := answer.printNotice()
	if _, err := os.Lstat(j.deliveryPath(r) + ".ack"); !os.IsNotExist(err) {
		return Reply{}, false
	}
	j.markDelivery(r)
	return r, true
}

// Only a numbered copy needs this check. A previous warning, a recovered
// fiscal result or an empty retirement marker cannot prove a print.
func (j Journal) mayPrintCopy(a Access, c Command) bool {
	fd := copyNumber(c.Request.Tasks[0])
	if fd == 0 {
		return false
	}
	entries, err := os.ReadDir(j.Dir)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		id, ok := strings.CutSuffix(entry.Name(), ".paper.end")
		if !ok || !uuid.MatchString(id) || !entry.Type().IsRegular() {
			continue
		}
		path := filepath.Join(j.Dir, id)
		i, ok := readIntent(path, a.Public+"/"+a.Serial+"/"+a.Device, id)
		if !ok || i.Receipt == "" {
			continue
		}
		r := readAnswer(path+".answer", i.Binding, id, i.Digest)
		p, ok := receiptProof(r, a.Serial, i, false)
		if ok && p.Position.FN == c.Guard.FN && p.Position.Registration == c.Guard.Registration &&
			p.Position.FD == fd && r.originalPrintDigest(path) != "" {
			return false
		}
	}
	return true
}
