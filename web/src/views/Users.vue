<template>
  <div>
    <div class="toolbar">
      <el-button type="primary" @click="openCreate">新建用户</el-button>
      <el-button @click="load">刷新</el-button>
      <el-input v-model="search" clearable placeholder="搜索用户名 / 角色" style="width: 220px" />
      <span class="muted">共 {{ filtered.length }} 个账号</span>
    </div>

    <el-card shadow="never">
      <el-table :data="filtered" v-loading="loading">
        <el-table-column label="用户名" min-width="160">
          <template #default="{ row }">
            <div>{{ row.username }}</div>
            <div class="muted mono">#{{ row.id }}</div>
          </template>
        </el-table-column>
        <el-table-column label="角色" width="110">
          <template #default="{ row }">
            <el-tag :type="row.role === 'admin' ? 'danger' : 'primary'" size="small">
              {{ row.role === 'admin' ? '管理员' : '普通用户' }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column label="状态" width="100">
          <template #default="{ row }">
            <el-tag v-if="row.enabled" type="success" size="small">启用</el-tag>
            <el-tag v-else type="info" size="small">禁用</el-tag>
          </template>
        </el-table-column>
        <el-table-column label="最近登录" width="170">
          <template #default="{ row }">{{ formatTime(row.last_login_at) }}</template>
        </el-table-column>
        <el-table-column label="创建时间" width="170">
          <template #default="{ row }">{{ formatTime(row.created_at) }}</template>
        </el-table-column>
        <el-table-column label="操作" width="330" fixed="right">
          <template #default="{ row }">
            <el-button link type="warning" @click="openGrant(row)">客户端授权</el-button>
            <el-button link type="primary" @click="openReset(row)">重置口令</el-button>
            <el-button link type="primary" :disabled="row.username === userState.username" @click="toggle(row)">
              {{ row.enabled ? '禁用' : '启用' }}
            </el-button>
            <el-button link type="danger" :disabled="row.username === userState.username" @click="remove(row)">删除</el-button>
          </template>
        </el-table-column>
      </el-table>
    </el-card>

    <el-dialog v-model="createVisible" title="新建用户" width="440px">
      <el-form :model="form" label-width="80px">
        <el-form-item label="用户名">
          <el-input v-model="form.username" placeholder="例如 zhangsan" />
        </el-form-item>
        <el-form-item label="口令">
          <el-input v-model="form.password" type="password" show-password placeholder="至少 8 位" />
        </el-form-item>
        <el-form-item label="角色">
          <el-select v-model="form.role" style="width: 100%">
            <el-option label="普通用户" value="user" />
            <el-option label="管理员" value="admin" />
          </el-select>
        </el-form-item>
      </el-form>
      <div class="muted">普通用户仅能看见仪表盘、内网客户端、用户端、端口代理；管理员拥有全部权限。</div>
      <template #footer>
        <el-button @click="createVisible = false">取消</el-button>
        <el-button type="primary" :loading="saving" @click="create">创建</el-button>
      </template>
    </el-dialog>

    <el-dialog v-model="grantVisible" :title="grantUser ? `客户端授权 - ${grantUser.username}` : '客户端授权'" width="560px">
      <el-alert type="info" :closable="false" show-icon
        title="勾选后该用户可完整管理对应的内网客户端"
        description="普通用户自己创建的内网客户端默认可见；用户端对所有登录用户默认可见，无需额外授权。" />
      <el-select v-model="grantIds" multiple filterable placeholder="选择内网客户端" style="width: 100%; margin-top: 14px">
        <el-option v-for="c in agentClients" :key="c.id" :label="`${c.name}（${c.online ? '在线' : '离线'}）`" :value="c.id" />
      </el-select>
      <div v-if="!agentClients.length" class="muted" style="margin-top: 8px">还没有内网客户端。</div>
      <template #footer>
        <el-button @click="grantVisible = false">取消</el-button>
        <el-button type="primary" :loading="grantSaving" @click="saveGrants">保存</el-button>
      </template>
    </el-dialog>

    <el-dialog v-model="resetVisible" :title="resetUser ? `重置口令 - ${resetUser.username}` : '重置口令'" width="420px">
      <el-input v-model="resetPassword" type="password" show-password placeholder="新口令，至少 8 位" />
      <div class="muted" style="margin-top: 8px">重置后该用户已有登录会话会立即失效。</div>
      <template #footer>
        <el-button @click="resetVisible = false">取消</el-button>
        <el-button type="primary" :loading="saving" @click="reset">确定</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup>
import { computed, onMounted, reactive, ref } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import api, { errText } from '../api'
import { userState } from '../router'
import { formatTime } from '../utils'

const items = ref([])
const search = ref('')
const loading = ref(false)
const saving = ref(false)
const createVisible = ref(false)
const grantVisible = ref(false)
const grantUser = ref(null)
const grantIds = ref([])
const grantSaving = ref(false)
const resetVisible = ref(false)
const resetUser = ref(null)
const resetPassword = ref('')
const form = reactive({ username: '', password: '', role: 'user' })

const agentClients = ref([])

const filtered = computed(() => {
  const q = search.value.trim().toLowerCase()
  if (!q) return items.value
  return items.value.filter((u) => [u.username, u.role === 'admin' ? '管理员' : '普通用户']
    .some((v) => (v || '').toLowerCase().includes(q)))
})

async function load() {
  loading.value = true
  try {
    const { data } = await api.get('/api/users')
    items.value = data.items || []
  } catch (e) {
    ElMessage.error(errText(e))
  } finally {
    loading.value = false
  }
}

async function loadAgentClients() {
  const { data } = await api.get('/api/clients', { params: { kind: 'agent' } })
  agentClients.value = data.items || []
}

function openCreate() {
  form.username = ''
  form.password = ''
  form.role = 'user'
  createVisible.value = true
}

async function create() {
  if (!form.username || !form.password) {
    ElMessage.warning('请填写用户名与口令')
    return
  }
  saving.value = true
  try {
    await api.post('/api/users', { ...form })
    ElMessage.success('已创建')
    createVisible.value = false
    await load()
  } catch (e) {
    ElMessage.error(errText(e))
  } finally {
    saving.value = false
  }
}

async function toggle(row) {
  try {
    await api.patch(`/api/users/${row.id}`, { enabled: !row.enabled })
    ElMessage.success(row.enabled ? '已禁用' : '已启用')
    await load()
  } catch (e) {
    ElMessage.error(errText(e))
  }
}

async function remove(row) {
  try {
    await ElMessageBox.confirm(`删除用户 ${row.username} 后不可恢复，确定继续？`, '删除用户', { type: 'warning' })
  } catch {
    return
  }
  try {
    await api.delete(`/api/users/${row.id}`)
    ElMessage.success('已删除')
    await load()
  } catch (e) {
    ElMessage.error(errText(e))
  }
}

async function openGrant(row) {
  grantUser.value = row
  grantIds.value = []
  try {
    await loadAgentClients()
    const { data } = await api.get(`/api/users/${row.id}/clients`)
    grantIds.value = data.client_ids || []
  } catch (e) {
    ElMessage.error(errText(e))
    return
  }
  grantVisible.value = true
}

async function saveGrants() {
  if (!grantUser.value) return
  grantSaving.value = true
  try {
    await api.put(`/api/users/${grantUser.value.id}/clients`, { client_ids: grantIds.value })
    ElMessage.success('授权已保存')
    grantVisible.value = false
  } catch (e) {
    ElMessage.error(errText(e))
  } finally {
    grantSaving.value = false
  }
}

function openReset(row) {
  resetUser.value = row
  resetPassword.value = ''
  resetVisible.value = true
}

async function reset() {
  if (!resetUser.value) return
  if (resetPassword.value.length < 8) {
    ElMessage.warning('口令至少 8 位')
    return
  }
  saving.value = true
  try {
    await api.post(`/api/users/${resetUser.value.id}/password`, { password: resetPassword.value })
    ElMessage.success('口令已重置')
    resetVisible.value = false
  } catch (e) {
    ElMessage.error(errText(e))
  } finally {
    saving.value = false
  }
}

onMounted(load)
</script>