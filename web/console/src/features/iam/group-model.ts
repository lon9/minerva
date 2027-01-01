export const groupsQueryKey = (projectId: string): readonly unknown[] => ["groups", projectId];
export const groupMembersQueryKey = (groupId: string): readonly unknown[] => ["group-members", groupId];
