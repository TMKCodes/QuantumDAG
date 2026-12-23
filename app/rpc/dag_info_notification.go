package rpc

import (
	"sync"
	"time"

	"github.com/QuantumDAG/QDAG/v2/app/appmessage"
	"github.com/QuantumDAG/QDAG/v2/app/rpc/rpchandlers"
)

// dagInfoNotificationInterval is the least time between two DAG info notifications. Virtual changes with every block,
// and what they describe is for people to look at.
const dagInfoNotificationInterval = time.Second

type dagInfoNotifications struct {
	mutex       sync.Mutex
	isScheduled bool
	lastSent    time.Time
}

// scheduleDagInfoNotification sends the DAG's info to the clients that want it: now, or when the last time was less
// than a second ago, once that second is over. The last change of a series is therefore always told.
func (m *Manager) scheduleDagInfoNotification() {
	if !m.context.NotificationManager.HasDagInfoChangedListeners() {
		return
	}
	notifications := &m.dagInfoNotifications
	notifications.mutex.Lock()
	defer notifications.mutex.Unlock()
	if notifications.isScheduled {
		return
	}
	notifications.isScheduled = true
	// Not on this goroutine, which is the consensus events handler: reading the info waits for the consensus lock.
	time.AfterFunc(time.Until(notifications.lastSent.Add(dagInfoNotificationInterval)), func() {
		spawn("scheduleDagInfoNotification", m.sendDagInfoNotification)
	})
}

func (m *Manager) sendDagInfoNotification() {
	notifications := &m.dagInfoNotifications
	notifications.mutex.Lock()
	// Before the info is read, so that a change during the reading schedules the next one.
	notifications.isScheduled, notifications.lastSent = false, time.Now()
	notifications.mutex.Unlock()

	// It reads the database, so the shutdown has to wait for it like for a request.
	if !m.startRequestHandler() {
		return
	}
	defer m.handlersRunning.Done()

	response, err := rpchandlers.HandleGetBlockDAGInfo(m.context, nil, nil)
	if err != nil {
		log.Warnf("Skipping a DAG info notification: %s", err)
		return
	}
	dagInfo := response.(*appmessage.GetBlockDAGInfoResponseMessage)
	if dagInfo.Error != nil {
		log.Warnf("Skipping a DAG info notification: %s", dagInfo.Error.Message)
		return
	}
	response, err = rpchandlers.HandleGetVirtualSelectedParentBlueScore(m.context, nil, nil)
	if err != nil {
		log.Warnf("Skipping a DAG info notification: %s", err)
		return
	}
	notification := &appmessage.DagInfoChangedNotificationMessage{
		DAGInfo:                        dagInfo,
		VirtualSelectedParentBlueScore: response.(*appmessage.GetVirtualSelectedParentBlueScoreResponseMessage).BlueScore,
	}
	if m.context.Config.UTXOIndex {
		// An error means that the index is being rebuilt. The rest is worth sending without the supply.
		circulatingSompi, err := m.context.UTXOIndex.GetCirculatingSompiSupply()
		notification.HasCirculatingSompi, notification.CirculatingSompi = err == nil, circulatingSompi
	}
	err = m.context.NotificationManager.NotifyDagInfoChanged(notification)
	if err != nil {
		log.Warnf("Could not send a DAG info notification: %s", err)
	}
}
