package sysdig

import (
	"context"
	"strconv"
	"strings"
	"time"

	v2 "github.com/draios/terraform-provider-sysdig/sysdig/internal/client/v2"
	"github.com/hashicorp/terraform-plugin-sdk/v2/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
)

func resourceSysdigGroupMapping() *schema.Resource {
	timeout := 5 * time.Minute

	return &schema.Resource{
		ReadContext:        resourceSysdigGroupMappingRead,
		CreateContext:      resourceSysdigGroupMappingCreate,
		UpdateContext:      resourceSysdigGroupMappingUpdate,
		DeleteContext:      resourceSysdigGroupMappingDelete,
		DeprecationMessage: "Use sysdig_sso_group_mapping instead. This resource will be removed in a future version.",
		Importer: &schema.ResourceImporter{
			StateContext: schema.ImportStatePassthroughContext,
		},
		Timeouts: &schema.ResourceTimeout{
			Create: schema.DefaultTimeout(timeout),
			Update: schema.DefaultTimeout(timeout),
			Read:   schema.DefaultTimeout(timeout),
			Delete: schema.DefaultTimeout(timeout),
		},
		Schema: map[string]*schema.Schema{
			"group_name": {
				Type:     schema.TypeString,
				Required: true,
			},
			"role": {
				Type:     schema.TypeString,
				Required: true,
			},
			"system_role": {
				Type:     schema.TypeString,
				Optional: true,
				Computed: true,
			},
			"team_map": {
				Type:     schema.TypeSet,
				Required: true,
				MaxItems: 1,
				Elem: &schema.Resource{
					Schema: map[string]*schema.Schema{
						"all_teams": {
							Type:     schema.TypeBool,
							Optional: true,
							Default:  false,
						},
						"team_ids": {
							Type:     schema.TypeList,
							Optional: true,
							Elem: &schema.Schema{
								Type: schema.TypeInt,
							},
						},
					},
				},
			},
			"weight": {
				Type:     schema.TypeInt,
				Optional: true,
			},
		},
	}
}

func resourceSysdigGroupMappingRead(ctx context.Context, d *schema.ResourceData, m any) diag.Diagnostics {
	client, err := m.(SysdigClients).sysdigCommonClientV2()
	if err != nil {
		return diag.FromErr(err)
	}

	id, err := strconv.Atoi(d.Id())
	if err != nil {
		return diag.FromErr(err)
	}

	groupMapping, err := client.GetGroupMapping(ctx, id)
	if err != nil {
		if err == v2.ErrGroupMappingNotFound {
			d.SetId("")
			return nil
		}
		return diag.FromErr(err)
	}

	err = groupMappingToResourceData(groupMapping, d)
	if err != nil {
		return diag.FromErr(err)
	}

	return nil
}

func resourceSysdigGroupMappingCreate(ctx context.Context, d *schema.ResourceData, m any) diag.Diagnostics {
	var err error

	client, err := m.(SysdigClients).sysdigCommonClientV2()
	if err != nil {
		return diag.FromErr(err)
	}

	groupMapping := groupMappingFromResourceData(d)
	groupMapping, err = createGroupMappingRetryingStaleTeams(ctx, client, groupMapping, d.Timeout(schema.TimeoutCreate), staleTeamsRetryInterval)
	if err != nil {
		return diag.FromErr(err)
	}

	d.SetId(strconv.Itoa(groupMapping.ID))

	resourceSysdigGroupMappingRead(ctx, d, m)

	return nil
}

// staleTeamsMessage is the backend error for team ids that are not (yet) visible to the customer.
const staleTeamsMessage = "Not all teams passed in the TeamMap exist"

// staleTeamsRetryInterval is the wait between attempts to create or update a group mapping.
const staleTeamsRetryInterval = 5 * time.Second

// createGroupMappingRetryingStaleTeams retries the creation while the backend answers that the teams in the
// team map do not exist. A team created moments earlier can be missing from the backend's per-customer team cache
// for a while, so the same request succeeds shortly after.
func createGroupMappingRetryingStaleTeams(ctx context.Context, client v2.GroupMappingInterface, gm *v2.GroupMapping, timeout, interval time.Duration) (*v2.GroupMapping, error) {
	return retryGroupMappingOnStaleTeams(ctx, gm, timeout, interval, func(ctx context.Context) (*v2.GroupMapping, error) {
		return client.CreateGroupMapping(ctx, gm)
	})
}

// updateGroupMappingRetryingStaleTeams is the update counterpart: the backend validates the team map of an update
// against the same per-customer team cache as a creation.
func updateGroupMappingRetryingStaleTeams(ctx context.Context, client v2.GroupMappingInterface, gm *v2.GroupMapping, id int, timeout, interval time.Duration) (*v2.GroupMapping, error) {
	return retryGroupMappingOnStaleTeams(ctx, gm, timeout, interval, func(ctx context.Context) (*v2.GroupMapping, error) {
		return client.UpdateGroupMapping(ctx, gm, id)
	})
}

func retryGroupMappingOnStaleTeams(ctx context.Context, gm *v2.GroupMapping, timeout, interval time.Duration, call func(context.Context) (*v2.GroupMapping, error)) (*v2.GroupMapping, error) {
	// The retry budget bounds every request and wait, not just the start of each attempt.
	retryCtx, cancel := context.WithTimeout(ctx, min(timeout, 2*time.Minute))
	defer cancel()

	var lastErr error
	for {
		created, err := call(retryCtx)
		if err == nil {
			return created, nil
		}
		if lastErr != nil && retryCtx.Err() != nil {
			// The budget expired while a retry was in flight: keep the backend cause, not the context error.
			return nil, lastErr
		}
		if !strings.Contains(err.Error(), staleTeamsMessage) || gm.TeamMap == nil || len(gm.TeamMap.TeamIDs) == 0 {
			return nil, err
		}
		lastErr = err

		select {
		case <-retryCtx.Done():
			// Budget expired or the caller cancelled while waiting: report the backend error.
			return nil, lastErr
		case <-time.After(interval):
		}
	}
}

func resourceSysdigGroupMappingUpdate(ctx context.Context, d *schema.ResourceData, m any) diag.Diagnostics {
	var err error

	client, err := m.(SysdigClients).sysdigCommonClientV2()
	if err != nil {
		return diag.FromErr(err)
	}

	groupMapping := groupMappingFromResourceData(d)
	id, err := strconv.Atoi(d.Id())
	if err != nil {
		return diag.FromErr(err)
	}

	groupMapping.ID = id
	_, err = updateGroupMappingRetryingStaleTeams(ctx, client, groupMapping, id, d.Timeout(schema.TimeoutUpdate), staleTeamsRetryInterval)
	if err != nil {
		return diag.FromErr(err)
	}

	resourceSysdigGroupMappingRead(ctx, d, m)

	return nil
}

func resourceSysdigGroupMappingDelete(ctx context.Context, d *schema.ResourceData, m any) diag.Diagnostics {
	client, err := m.(SysdigClients).sysdigCommonClientV2()
	if err != nil {
		return diag.FromErr(err)
	}

	id, err := strconv.Atoi(d.Id())
	if err != nil {
		return diag.FromErr(err)
	}

	err = client.DeleteGroupMapping(ctx, id)
	if err != nil {
		return diag.FromErr(err)
	}

	return nil
}

func groupMappingFromResourceData(d *schema.ResourceData) *v2.GroupMapping {
	return &v2.GroupMapping{
		GroupName:  d.Get("group_name").(string),
		Role:       d.Get("role").(string),
		SystemRole: d.Get("system_role").(string),
		TeamMap:    teamMapFromResourceData(d),
		Weight:     d.Get("weight").(int),
	}
}

func teamMapFromResourceData(d *schema.ResourceData) *v2.TeamMap {
	teamMap := d.Get("team_map").(*schema.Set).List()[0].(map[string]any)
	teamIDsInterface := teamMap["team_ids"].([]any)
	teamIDs := make([]int, len(teamIDsInterface))
	for i, teamID := range teamIDsInterface {
		teamIDs[i] = teamID.(int)
	}

	return &v2.TeamMap{
		AllTeams: teamMap["all_teams"].(bool),
		TeamIDs:  teamIDs,
	}
}

func teamMapToResourceData(teamMap *v2.TeamMap) map[string]any {
	return map[string]any{
		"all_teams": teamMap.AllTeams,
		"team_ids":  teamMap.TeamIDs,
	}
}

func groupMappingToResourceData(groupMapping *v2.GroupMapping, d *schema.ResourceData) error {
	err := d.Set("group_name", groupMapping.GroupName)
	if err != nil {
		return err
	}
	err = d.Set("role", groupMapping.Role)
	if err != nil {
		return err
	}
	err = d.Set("system_role", groupMapping.SystemRole)
	if err != nil {
		return err
	}
	err = d.Set("team_map", []map[string]any{teamMapToResourceData(groupMapping.TeamMap)})
	if err != nil {
		return err
	}

	return nil
}
