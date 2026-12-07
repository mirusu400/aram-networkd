package protocol

import (
	"bytes"
	"encoding/binary"
	"math"
	"slices"
)

const HeroService = "heroes-lore"

// HeroAccount contains the roster configuration and local character summaries
// synchronized by Heroes Lore when it enters the KTF network.
type HeroAccount struct {
	Formation  []byte     `json:"formation,omitempty"`
	Characters [6]uint32  `json:"characters"`
	Revision   uint32     `json:"revision"`
	Gold       uint32     `json:"gold,omitempty"`
	LastItemID uint32     `json:"last_item_id,omitempty"`
	Warehouse  []HeroItem `json:"warehouse,omitempty"`
}

// HeroItem is the game's 31-byte warehouse entry. Four network-order words
// follow its fifteen byte-sized item attributes.
type HeroItem [31]byte

func (item HeroItem) id() uint32 { return binary.BigEndian.Uint32(item[23:]) }

func (account HeroAccount) Valid() bool {
	if len(account.Formation) != 0 && !validHeroFormation(account.Formation) || len(account.Warehouse) > 10 || account.Gold > math.MaxInt32 {
		return false
	}
	seen := make(map[uint32]bool)
	for _, item := range account.Warehouse {
		id := item.id()
		if item[0] > 22 || id == 0 || id > account.LastItemID || seen[id] {
			return false
		}
		seen[id] = true
	}
	return true
}

func validHeroFormation(data []byte) bool {
	if len(data) != 18 {
		return false
	}
	for _, slot := range data {
		if slot != 0xff && slot >= 18 {
			return false
		}
	}
	return true
}

func HeroWarehouseMutation(frame []byte) bool {
	return len(frame) >= 5 && (frame[4] == 0x22 || frame[4] == 0x29 || frame[4] == 0x2a)
}

func heroReply(body []byte) []byte {
	packet := binary.BigEndian.AppendUint32(nil, uint32(len(body)+4))
	return brewDatagramReply(append(packet, body...))
}

// HeroExchange returns a replacement account and its reply; callers commit it
// only after checking the reply budget and successfully saving the change.
func HeroExchange(account HeroAccount, number string, packet []byte) (HeroAccount, []byte, error) {
	if len(packet) < 5 || len(packet) > 4096 || binary.BigEndian.Uint32(packet) != uint32(len(packet)) || !validHandsetNumber(number) {
		return account, nil, ErrInvalidFrame
	}
	cmd, data := packet[4], packet[5:]
	body := []byte{cmd}
	switch cmd {
	case 0: // Look up the attached handset's network ID.
		if len(data) != 16 {
			return account, nil, ErrInvalidFrame
		}
		// Use the handset's virtual number for the character-independent
		// network ID. The historical carrier identifier in the query is shared
		// by emulated copies and cannot identify a player.
		body = binary.BigEndian.AppendUint32(body, uint32(len(number)))
		body = append(body, number...)
		body = append(body, 0)
		body = binary.BigEndian.AppendUint32(body, 0)
		body = binary.BigEndian.AppendUint32(body, 0)
	case 0x1e: // Nine team slots followed by nine book slots.
		if len(data) != 0 {
			return account, nil, ErrInvalidFrame
		}
		if len(account.Formation) == 0 {
			body = append(body, bytes.Repeat([]byte{0xff}, 18)...)
		} else {
			body = append(body, account.Formation...)
		}
	case 0x1f:
		if !validHeroFormation(data) {
			return account, nil, ErrInvalidFrame
		}
		account.Formation = bytes.Clone(data)
	case 0x23:
		if len(data) != 24 {
			return account, nil, ErrInvalidFrame
		}
		for i := range account.Characters {
			account.Characters[i] = binary.BigEndian.Uint32(data[4*i:])
		}
	case 0x50: // The client acknowledges its local synchronization sequence.
		if len(data) != 24 {
			return account, nil, ErrInvalidFrame
		}
		account.Revision = binary.BigEndian.Uint32(data)
		body = append(body, 1)
	case 0x39: // Enter the player's shop.
		if len(data) != 0 {
			return account, nil, ErrInvalidFrame
		}
		// No outstanding market sales for this handset.
		body = append(body, 0)
	case 0x2b: // Up to ten item rows, then the warehouse's gold balance.
		if len(data) != 4 || binary.BigEndian.Uint32(data) != 0 {
			return account, nil, ErrInvalidFrame
		}
		for _, item := range account.Warehouse {
			// The inbound item decoder reads these two attributes in reverse order.
			item[9], item[10] = item[10], item[9]
			body = append(body, item[:]...)
		}
		body = binary.BigEndian.AppendUint32(body, account.Gold)
	case 0x29: // Move one inventory item into the warehouse.
		if len(data) != 31 || data[0] > 22 {
			return account, nil, ErrInvalidFrame
		}
		if len(account.Warehouse) == 10 || account.LastItemID == math.MaxUint32 {
			body = append(body, 0)
			break
		}
		account.LastItemID++
		item := HeroItem(data)
		binary.BigEndian.PutUint32(item[23:], account.LastItemID)
		account.Warehouse = append(slices.Clone(account.Warehouse), item)
		body = append(body, 1)
		body = binary.BigEndian.AppendUint32(body, account.LastItemID)
	case 0x2a: // Move the selected warehouse row back to the handset.
		if len(data) != 4 {
			return account, nil, ErrInvalidFrame
		}
		id := binary.BigEndian.Uint32(data)
		index := slices.IndexFunc(account.Warehouse, func(item HeroItem) bool { return item.id() == id })
		if index < 0 {
			body = append(body, 0)
			break
		}
		account.Warehouse = slices.Delete(slices.Clone(account.Warehouse), index, index+1)
		body = append(body, 1)
	case 0x22: // Move gold between the attached save and its warehouse.
		if len(data) != 5 {
			return account, nil, ErrInvalidFrame
		}
		gold := binary.BigEndian.Uint32(data[1:])
		if gold == 0 || gold > math.MaxInt32 {
			return account, nil, ErrInvalidFrame
		}
		switch data[0] {
		case 0:
			if gold > math.MaxInt32-account.Gold {
				return account, nil, ErrInvalidFrame
			}
			account.Gold += gold
		case 1:
			if gold > account.Gold {
				return account, nil, ErrInvalidFrame
			}
			account.Gold -= gold
		default:
			return account, nil, ErrInvalidFrame
		}
	case 0x32: // Idle heartbeat.
		if len(data) != 0 {
			return account, nil, ErrInvalidFrame
		}
	default:
		return account, nil, ErrInvalidFrame
	}
	return account, heroReply(body), nil
}
